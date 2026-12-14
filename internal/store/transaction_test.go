package store_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/schliz/deckel/internal/service/anonymize"
	"github.com/schliz/deckel/internal/store"
	"github.com/schliz/deckel/internal/testdb"
)

func TestCancelTransaction(t *testing.T) {
	pool := testdb.New(t)
	ctx := context.Background()
	uid := testdb.CreateUser(t, pool, "cancel")

	t.Run("missing", func(t *testing.T) {
		if err := store.CancelTransaction(ctx, pool, -42, uid); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("err = %v, want ErrNotFound", err)
		}
	})

	t.Run("success then already cancelled", func(t *testing.T) {
		id := testdb.CreateTransaction(t, pool, uid, -150, "purchase", time.Time{})
		if err := store.CancelTransaction(ctx, pool, id, uid); err != nil {
			t.Fatal(err)
		}
		orig, err := store.GetTransaction(ctx, pool, id)
		if err != nil {
			t.Fatal(err)
		}
		if orig.CancelledAt == nil {
			t.Error("original not marked cancelled")
		}
		var n int
		var sum int64
		if err := pool.QueryRow(ctx, `SELECT COUNT(*), COALESCE(SUM(amount),0) FROM transactions WHERE cancels_id = $1 AND type = 'cancellation' AND user_id = $2`, id, uid).Scan(&n, &sum); err != nil {
			t.Fatal(err)
		}
		if n != 1 || sum != 150 {
			t.Errorf("counter bookings = %d (sum %d), want 1 (sum 150)", n, sum)
		}
		if err := store.CancelTransaction(ctx, pool, id, uid); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("second cancel err = %v, want ErrNotFound", err)
		}
	})

	t.Run("anonymized leaves original untouched", func(t *testing.T) {
		old := time.Now().AddDate(0, -45, 0)
		id := testdb.CreateTransaction(t, pool, uid, -100, "purchase", old)
		if _, err := anonymize.Run(ctx, store.New(pool), 36, "test", false); err != nil {
			t.Fatal(err)
		}
		// Run on the pool and inside a transaction.
		if err := store.CancelTransaction(ctx, pool, id, uid); !errors.Is(err, store.ErrAnonymized) {
			t.Fatalf("err = %v, want ErrAnonymized", err)
		}
		err := store.New(pool).WithTx(ctx, func(tx pgx.Tx) error {
			return store.CancelTransaction(ctx, tx, id, uid)
		})
		if !errors.Is(err, store.ErrAnonymized) {
			t.Fatalf("in tx err = %v, want ErrAnonymized", err)
		}
		orig, err := store.GetTransaction(ctx, pool, id)
		if err != nil {
			t.Fatal(err)
		}
		if orig.CancelledAt != nil {
			t.Error("anonymized original was marked cancelled")
		}
		var n int
		if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM transactions WHERE cancels_id = $1`, id).Scan(&n); err != nil {
			t.Fatal(err)
		}
		if n != 0 {
			t.Errorf("%d counter bookings created for anonymized transaction", n)
		}
	})

	t.Run("concurrent cancel yields exactly one success", func(t *testing.T) {
		id := testdb.CreateTransaction(t, pool, uid, -50, "purchase", time.Time{})
		errs := make(chan error, 2)
		for range 2 {
			go func() { errs <- store.CancelTransaction(ctx, pool, id, uid) }()
		}
		var ok, notFound int
		for range 2 {
			switch err := <-errs; {
			case err == nil:
				ok++
			case errors.Is(err, store.ErrNotFound):
				notFound++
			default:
				t.Fatalf("unexpected error: %v", err)
			}
		}
		if ok != 1 || notFound != 1 {
			t.Fatalf("ok=%d notFound=%d, want 1/1", ok, notFound)
		}
	})
}
