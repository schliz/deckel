package store_test

import (
	"context"
	"testing"
	"time"

	"github.com/schliz/deckel/internal/service/anonymize"
	"github.com/schliz/deckel/internal/store"
	"github.com/schliz/deckel/internal/testdb"
)

func TestAnonymizeDescriptionScrubbing(t *testing.T) {
	ctx := context.Background()
	old := time.Now().AddDate(0, -40, 0)

	for _, scrub := range []bool{false, true} {
		pool := testdb.New(t)
		uid := testdb.CreateUser(t, pool, "scrub")
		types := []struct {
			typ    string
			amount int64
			want   string // description after a scrubbing run
		}{
			{"custom", -500, "Eigenbuchung (anonymisiert)"},
			{"deposit", 2000, "Einzahlung (anonymisiert)"},
			{"cancellation", 250, "Storno (anonymisiert)"},
			{"purchase", -250, "geheimer Freitext"},
		}
		ids := make([]int64, len(types))
		for i, tc := range types {
			ids[i] = testdb.CreateTransaction(t, pool, uid, tc.amount, tc.typ, old)
			if _, err := pool.Exec(ctx, `UPDATE transactions SET description = 'geheimer Freitext', item_title = 'Bier' WHERE id = $1`, ids[i]); err != nil {
				t.Fatal(err)
			}
		}

		before, err := store.GetUserBalance(ctx, pool, uid)
		if err != nil {
			t.Fatal(err)
		}
		res, err := anonymize.Run(ctx, store.New(pool), 36, "test", scrub)
		if err != nil {
			t.Fatal(err)
		}
		if !res.Ran || res.ScrubbedDescriptions != scrub {
			t.Fatalf("scrub=%v: result %+v", scrub, res)
		}
		after, err := store.GetUserBalance(ctx, pool, uid)
		if err != nil {
			t.Fatal(err)
		}
		if after != before {
			t.Errorf("scrub=%v: balance %d -> %d", scrub, before, after)
		}

		for i, tc := range types {
			var desc, title string
			var amount int64
			var typ string
			var anon bool
			err := pool.QueryRow(ctx, `SELECT description, item_title, amount, type, anonymized_at IS NOT NULL FROM transactions WHERE id = $1`, ids[i]).
				Scan(&desc, &title, &amount, &typ, &anon)
			if err != nil {
				t.Fatal(err)
			}
			want := "geheimer Freitext"
			if scrub {
				want = tc.want
			}
			if desc != want {
				t.Errorf("scrub=%v %s: description = %q, want %q", scrub, tc.typ, desc, want)
			}
			if title != "Bier" || amount != tc.amount || typ != tc.typ || !anon {
				t.Errorf("scrub=%v %s: item_title/amount/type/anonymized changed: %q %d %q %v", scrub, tc.typ, title, amount, typ, anon)
			}
		}
	}
}
