// Package testdb provides a PostgreSQL database for integration tests.
//
// The database is taken from the environment variable DECKEL_TEST_DATABASE_URL
// (for example postgres://deckel:deckel@localhost:55432/deckel_test?sslmode=disable).
// When it is unset, New skips the calling test, so plain `go test ./...`
// keeps working without a database.
//
// On first use in a process New applies all embedded goose migrations
// (serialised across test binaries with a Postgres advisory lock, since
// `go test ./...` runs packages in parallel against the same database).
// The database is shared and never reset: tests must create their own data
// with unique values (see the Create* helpers, which generate unique emails)
// and must not assume the tables are empty.
package testdb

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"

	"github.com/schliz/deckel/migrations"
)

// EnvVar names the environment variable holding the test database URL.
const EnvVar = "DECKEL_TEST_DATABASE_URL"

// migrateLockKey is the advisory lock key serialising migrations across processes.
const migrateLockKey int64 = 0x6465636b // "deck"

var (
	migrateOnce sync.Once
	migrateErr  error
	uniqueSeq   atomic.Int64
)

// New returns a pool connected to the test database, with migrations applied.
// The pool is closed via t.Cleanup. The test is skipped if DECKEL_TEST_DATABASE_URL is unset.
func New(t testing.TB) *pgxpool.Pool {
	t.Helper()
	url := os.Getenv(EnvVar)
	if url == "" {
		t.Skipf("%s not set; skipping database integration test", EnvVar)
	}

	migrateOnce.Do(func() { migrateErr = migrate(url) })
	if migrateErr != nil {
		t.Fatalf("testdb: migrate: %v", migrateErr)
	}

	pool, err := pgxpool.New(context.Background(), url)
	if err != nil {
		t.Fatalf("testdb: connect: %v", err)
	}
	t.Cleanup(pool.Close)
	return pool
}

func migrate(url string) error {
	ctx := context.Background()
	db, err := sql.Open("pgx", url)
	if err != nil {
		return err
	}
	defer db.Close()

	conn, err := db.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	if _, err := conn.ExecContext(ctx, `SELECT pg_advisory_lock($1)`, migrateLockKey); err != nil {
		return err
	}
	defer func() { _, _ = conn.ExecContext(ctx, `SELECT pg_advisory_unlock($1)`, migrateLockKey) }()

	goose.SetBaseFS(migrations.FS)
	if err := goose.SetDialect("postgres"); err != nil {
		return err
	}
	return goose.Up(db, ".")
}

// DB is the subset of pgxpool.Pool / pgx.Tx used by the helpers.
type DB interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// UniqueEmail returns an email address that has not been used in this
// database by any earlier call (process id and time make it collision-free
// across test binaries and repeated runs).
func UniqueEmail(prefix string) string {
	return fmt.Sprintf("%s-%d-%d-%d@test.example", prefix, time.Now().UnixNano(), uniqueSeq.Add(1), os.Getpid())
}

// CreateUser inserts an active member with a unique email and returns its id.
func CreateUser(t testing.TB, db DB, prefix string) int64 {
	t.Helper()
	var id int64
	err := db.QueryRow(context.Background(), `
		INSERT INTO users (email, full_name, given_name, family_name, is_active)
		VALUES ($1, $2, $3, $4, TRUE) RETURNING id`,
		UniqueEmail(prefix), prefix+" User", prefix, "User").Scan(&id)
	if err != nil {
		t.Fatalf("testdb: create user: %v", err)
	}
	return id
}

// CreateCategory inserts a category with a unique name and returns its id.
func CreateCategory(t testing.TB, db DB, prefix string) int64 {
	t.Helper()
	var id int64
	err := db.QueryRow(context.Background(), `
		INSERT INTO categories (name, sort_order) VALUES ($1, 0) RETURNING id`,
		UniqueEmail(prefix)).Scan(&id)
	if err != nil {
		t.Fatalf("testdb: create category: %v", err)
	}
	return id
}

// CreateItem inserts an item (both prices set to price cents) into a new category and returns its id.
func CreateItem(t testing.TB, db DB, prefix string, price int64) int64 {
	t.Helper()
	cat := CreateCategory(t, db, prefix)
	var id int64
	err := db.QueryRow(context.Background(), `
		INSERT INTO items (category_id, name, price_barteamer, price_helfer, sort_order)
		VALUES ($1, $2, $3, $3, 0) RETURNING id`,
		cat, UniqueEmail(prefix), price).Scan(&id)
	if err != nil {
		t.Fatalf("testdb: create item: %v", err)
	}
	return id
}

// CreateTransaction inserts a transaction of the given type and amount for
// userID, created at createdAt (the zero time means now), and returns its id.
func CreateTransaction(t testing.TB, db DB, userID, amount int64, typ string, createdAt time.Time) int64 {
	t.Helper()
	if createdAt.IsZero() {
		createdAt = time.Now()
	}
	var id int64
	err := db.QueryRow(context.Background(), `
		INSERT INTO transactions (user_id, amount, description, type, created_at)
		VALUES ($1, $2, 'testdb', $3, $4) RETURNING id`,
		userID, amount, typ, createdAt).Scan(&id)
	if err != nil {
		t.Fatalf("testdb: create transaction: %v", err)
	}
	return id
}
