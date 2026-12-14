package handler

import (
	"context"
	"testing"
	"time"

	"github.com/schliz/deckel/internal/auth"
	"github.com/schliz/deckel/internal/store"
	"github.com/schliz/deckel/internal/testdb"
)

func TestHeaderStatsDataLeaderboardSwitch(t *testing.T) {
	pool := testdb.New(t)
	ctx := context.Background()

	orig, err := store.GetSettings(ctx, pool)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.UpdateSettings(ctx, pool, orig) })

	member := &auth.RequestUser{ID: testdb.CreateUser(t, pool, "hs-member")}
	admin := &auth.RequestUser{ID: testdb.CreateUser(t, pool, "hs-admin"), IsAdmin: true}
	testdb.CreateTransaction(t, pool, member.ID, 700, "deposit", time.Time{})

	has := func(data map[string]any, key string) bool { _, ok := data[key]; return ok }

	for _, on := range []bool{true, false} {
		s := *orig
		s.ShowLeaderboard = on
		if err := store.UpdateSettings(ctx, pool, &s); err != nil {
			t.Fatal(err)
		}

		md, err := HeaderStatsData(ctx, pool, member)
		if err != nil {
			t.Fatal(err)
		}
		if md["UserBalance"] != int64(700) {
			t.Errorf("leaderboard=%v: member balance = %v, want 700", on, md["UserBalance"])
		}
		for _, k := range []string{"TotalBalance", "UserRank", "TotalUsers"} {
			if has(md, k) != on {
				t.Errorf("leaderboard=%v: member data has %s = %v", on, k, has(md, k))
			}
		}
		if has(md, "NegativeBalancesSum") {
			t.Errorf("leaderboard=%v: member data must not carry NegativeBalancesSum", on)
		}

		ad, err := HeaderStatsData(ctx, pool, admin)
		if err != nil {
			t.Fatal(err)
		}
		for _, k := range []string{"TotalBalance", "UserRank", "TotalUsers", "NegativeBalancesSum"} {
			if !has(ad, k) {
				t.Errorf("leaderboard=%v: admin data lacks %s", on, k)
			}
		}
	}
}
