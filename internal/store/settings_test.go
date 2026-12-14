package store_test

import (
	"context"
	"testing"

	"github.com/schliz/deckel/internal/store"
	"github.com/schliz/deckel/internal/testdb"
)

func TestSettingsCache(t *testing.T) {
	pool := testdb.New(t)
	ctx := context.Background()
	store.InvalidateSettingsCache()

	orig, err := store.GetSettings(ctx, pool)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := store.UpdateSettings(ctx, pool, orig); err != nil {
			t.Errorf("restore settings: %v", err)
		}
	})

	// A change behind the cache's back is not visible while cached.
	if _, err := pool.Exec(ctx, `UPDATE settings SET pagination_size = $1 WHERE id = 1`, orig.PaginationSize+1); err != nil {
		t.Fatal(err)
	}
	cached, err := store.GetSettings(ctx, pool)
	if err != nil {
		t.Fatal(err)
	}
	if cached.PaginationSize != orig.PaginationSize {
		t.Fatalf("expected cached value %d, got %d", orig.PaginationSize, cached.PaginationSize)
	}

	// Returned values are copies: mutating one must not leak into the cache.
	cached.PaginationSize = 999
	again, _ := store.GetSettings(ctx, pool)
	if again.PaginationSize != orig.PaginationSize {
		t.Fatalf("cache was mutated through returned pointer: %d", again.PaginationSize)
	}

	// UpdateSettings invalidates.
	upd := *orig
	upd.PaginationSize = orig.PaginationSize + 2
	if err := store.UpdateSettings(ctx, pool, &upd); err != nil {
		t.Fatal(err)
	}
	fresh, err := store.GetSettings(ctx, pool)
	if err != nil {
		t.Fatal(err)
	}
	if fresh.PaginationSize != upd.PaginationSize {
		t.Fatalf("after update got %d, want %d", fresh.PaginationSize, upd.PaginationSize)
	}
}
