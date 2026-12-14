package auth

import (
	"context"
	"os"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/schliz/deckel/internal/store"
)

// Requires a migrated database: DECKEL_TEST_DATABASE_URL (skipped when unset).
func TestResolveUserSubjectBinding(t *testing.T) {
	url := os.Getenv("DECKEL_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("DECKEL_TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()

	const e1, e2, e3 = "ident-a@test.invalid", "ident-b@test.invalid", "ident-c@test.invalid"
	cleanup := func() {
		pool.Exec(ctx, `DELETE FROM users WHERE email IN ($1,$2,$3)`, e1, e2, e3)
	}
	cleanup()
	t.Cleanup(cleanup)

	// First login without subject: created, no subject.
	u, err := resolveUser(ctx, pool, "", e1, "A", "A", "", false, false)
	if err != nil {
		t.Fatal(err)
	}
	// Login with subject binds it to the existing email row.
	u2, err := resolveUser(ctx, pool, "sub-1", e1, "A", "A", "", false, false)
	if err != nil || u2.ID != u.ID {
		t.Fatalf("bind: %v id %v vs %v", err, u2, u)
	}
	// Email changed at the IdP: same row, email updated.
	u3, err := resolveUser(ctx, pool, "sub-1", e2, "A", "A", "", false, false)
	if err != nil || u3.ID != u.ID || u3.Email != e2 {
		t.Fatalf("email change: %v %+v", err, u3)
	}
	// Different subject claiming the (new) email of a bound row: refused.
	if _, err := resolveUser(ctx, pool, "sub-2", e2, "", "", "", false, false); err == nil {
		t.Fatal("want identity conflict")
	}
	// Another user takes the old email; sub-1 moving to it keeps old email.
	other, err := resolveUser(ctx, pool, "sub-3", e3, "", "", "", false, false)
	if err != nil {
		t.Fatal(err)
	}
	u4, err := resolveUser(ctx, pool, "sub-1", e3, "A", "A", "", false, false)
	if err != nil || u4.ID != u.ID || u4.Email != e2 || other.ID == u.ID {
		t.Fatalf("taken email: %v %+v", err, u4)
	}
	if _, err := store.GetUserBySubject(ctx, pool, "sub-3"); err != nil {
		t.Fatal(err)
	}
}
