package store_test

import (
	"context"
	"os"
	"strconv"
	"testing"

	"github.com/schliz/deckel/internal/store"
	"github.com/schliz/deckel/internal/testdb"
)

// TestSeedFilesApply checks that the e2e seed files apply cleanly on top of
// the migrated schema (constraints from migration 007 included) and that the
// seeded fixtures yield the balance documented in seed.sql.
func TestSeedFilesApply(t *testing.T) {
	pool := testdb.New(t)
	ctx := context.Background()
	store.InvalidateSettingsCache()

	for _, f := range []string{"../../test/seed.sql", "../../test/seed_demo_members.sql"} {
		sql, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for i := 0; i < 2; i++ { // re-runnable
			if _, err := pool.Exec(ctx, string(sql)); err != nil {
				t.Fatalf("apply %s (run %d): %v", f, i+1, err)
			}
		}
	}
	store.InvalidateSettingsCache()

	got, err := store.GetUserBalance(ctx, pool, 901)
	if err != nil {
		t.Fatal(err)
	}
	if got != 500 {
		t.Errorf("seed user 901 balance = %d, want 500", got)
	}
}

func TestConstraints(t *testing.T) {
	pool := testdb.New(t)
	ctx := context.Background()
	uid := testdb.CreateUser(t, pool, "cons")

	bad := map[string]string{
		"unknown type":    `INSERT INTO transactions (user_id, amount, type) VALUES (` + strconv.FormatInt(uid, 10) + `, 1, 'bogus')`,
		"huge amount":     `INSERT INTO transactions (user_id, amount, type) VALUES (` + strconv.FormatInt(uid, 10) + `, 100000001, 'deposit')`,
		"null type":       `INSERT INTO transactions (user_id, amount, type) VALUES (` + strconv.FormatInt(uid, 10) + `, 1, NULL)`,
		"zero price":      `INSERT INTO items (category_id, name, price_barteamer, price_helfer) VALUES ((SELECT MIN(id) FROM categories), 'x', 0, 1)`,
		"huge price":      `INSERT INTO items (category_id, name, price_barteamer, price_helfer) VALUES ((SELECT MIN(id) FROM categories), 'x', 1, 10000001)`,
		"settings range":  `UPDATE settings SET pagination_size = 0 WHERE id = 1`,
		"null given_name": `INSERT INTO users (email, given_name) VALUES ('c@x.example', NULL)`,
	}
	testdb.CreateCategory(t, pool, "cons") // ensure a category exists for item checks
	for name, q := range bad {
		if _, err := pool.Exec(ctx, q); err == nil {
			t.Errorf("%s: expected constraint violation", name)
		}
	}

	// Users inserted without names get '' instead of NULL (seed pitfall).
	var gn string
	if err := pool.QueryRow(ctx, `INSERT INTO users (email) VALUES ($1) RETURNING given_name`, testdb.UniqueEmail("nonames")).Scan(&gn); err != nil {
		t.Fatal(err)
	}
	if gn != "" {
		t.Errorf("given_name = %q, want empty", gn)
	}
}
