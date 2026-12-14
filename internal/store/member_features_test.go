package store_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/schliz/deckel/internal/store"
	"github.com/schliz/deckel/internal/testdb"
)

func itemName(t *testing.T, db store.DBTX, id int64) string {
	t.Helper()
	var n string
	if err := db.QueryRow(context.Background(), `SELECT name FROM items WHERE id = $1`, id).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func insertPurchase(t *testing.T, db store.DBTX, userID int64, title string, at time.Time, cancelled bool) {
	t.Helper()
	var cancelledAt *time.Time
	if cancelled {
		cancelledAt = &at
	}
	_, err := db.Exec(context.Background(), `
		INSERT INTO transactions (user_id, amount, item_title, unit_price, quantity, type, created_by_user_id, created_at, cancelled_at)
		VALUES ($1, -150, $2, 150, 1, 'purchase', $1, $3, $4)`, userID, title, at, cancelledAt)
	if err != nil {
		t.Fatal(err)
	}
}

func TestFavorites(t *testing.T) {
	pool := testdb.New(t)
	ctx := context.Background()
	u := testdb.CreateUser(t, pool, "fav")
	other := testdb.CreateUser(t, pool, "fav-other")
	a := testdb.CreateItem(t, pool, "fav-a", 150)
	b := testdb.CreateItem(t, pool, "fav-b", 200)

	on, err := store.ToggleFavorite(ctx, pool, u, a)
	if err != nil || !on {
		t.Fatalf("toggle on: %v %v", on, err)
	}
	if on, err = store.ToggleFavorite(ctx, pool, u, b); err != nil || !on {
		t.Fatalf("toggle b on: %v %v", on, err)
	}
	if _, err := store.ToggleFavorite(ctx, pool, other, a); err != nil {
		t.Fatal(err)
	}
	favs, err := store.ListFavoriteItems(ctx, pool, u)
	if err != nil || len(favs) != 2 || favs[0].ID != b {
		t.Fatalf("favourites = %+v, %v (want b then a)", favs, err)
	}

	// Soft-deleted items disappear from the list but can still be unstarred.
	if err := store.SoftDeleteItem(ctx, pool, a); err != nil {
		t.Fatal(err)
	}
	favs, _ = store.ListFavoriteItems(ctx, pool, u)
	if len(favs) != 1 || favs[0].ID != b {
		t.Fatalf("soft-deleted item listed: %+v", favs)
	}
	if on, err = store.ToggleFavorite(ctx, pool, u, a); err != nil || on {
		t.Fatalf("unstar deleted: %v %v", on, err)
	}
	// A deleted item cannot become a favourite; unknown items neither.
	if _, err := store.ToggleFavorite(ctx, pool, u, a); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("starring deleted item: err = %v", err)
	}
	if _, err := store.ToggleFavorite(ctx, pool, u, -1); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("starring unknown item: err = %v", err)
	}
	// Toggle off.
	if on, err = store.ToggleFavorite(ctx, pool, u, b); err != nil || on {
		t.Fatalf("toggle off: %v %v", on, err)
	}

	// Cascade on user delete.
	if _, err := store.ToggleFavorite(ctx, pool, other, b); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `DELETE FROM users WHERE id = $1`, other); err != nil {
		t.Fatalf("delete user with favourites: %v", err)
	}
}

func TestRecentItems(t *testing.T) {
	pool := testdb.New(t)
	ctx := context.Background()
	u := testdb.CreateUser(t, pool, "recent")
	now := time.Now()

	ids := make([]int64, 7)
	for i := range ids {
		ids[i] = testdb.CreateItem(t, pool, "recent", 100)
	}
	// ids[0] oldest ... ids[5] newest, within the window; ids[5] bought twice.
	for i := 0; i < 6; i++ {
		insertPurchase(t, pool, u, itemName(t, pool, ids[i]), now.Add(-time.Duration(60-i)*time.Hour), false)
	}
	insertPurchase(t, pool, u, itemName(t, pool, ids[5]), now.Add(-70*time.Minute), false)
	// ids[6]: only cancelled purchase; and an item too old; and a deleted one.
	insertPurchase(t, pool, u, itemName(t, pool, ids[6]), now.Add(-time.Hour), true)
	old := testdb.CreateItem(t, pool, "recent-old", 100)
	insertPurchase(t, pool, u, itemName(t, pool, old), now.AddDate(0, 0, -61), false)
	gone := testdb.CreateItem(t, pool, "recent-gone", 100)
	insertPurchase(t, pool, u, itemName(t, pool, gone), now.Add(-time.Minute), false)
	if err := store.SoftDeleteItem(ctx, pool, gone); err != nil {
		t.Fatal(err)
	}
	// Someone else's purchase of an unrelated item does not show up.
	other := testdb.CreateUser(t, pool, "recent-other")
	foreign := testdb.CreateItem(t, pool, "recent-foreign", 100)
	insertPurchase(t, pool, other, itemName(t, pool, foreign), now, false)

	got, err := store.ListRecentItems(ctx, pool, u, now.AddDate(0, 0, -60), 5)
	if err != nil {
		t.Fatal(err)
	}
	want := []int64{ids[5], ids[4], ids[3], ids[2], ids[1]}
	if len(got) != len(want) {
		t.Fatalf("got %d items, want %d: %+v", len(got), len(want), got)
	}
	for i, it := range got {
		if it.ID != want[i] {
			t.Errorf("position %d: item %d, want %d", i, it.ID, want[i])
		}
	}
}

func TestForeignBookingNotices(t *testing.T) {
	pool := testdb.New(t)
	ctx := context.Background()
	u := testdb.CreateUser(t, pool, "notice")
	var kiosk, admin int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO users (email, full_name, given_name, family_name, is_active, is_kiosk)
		VALUES ($1, 'Kiosk', 'K', 'K', TRUE, TRUE) RETURNING id`, testdb.UniqueEmail("kiosk")).Scan(&kiosk); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO users (email, full_name, given_name, family_name, is_active, is_admin)
		VALUES ($1, 'Admin', 'A', 'A', TRUE, TRUE) RETURNING id`, testdb.UniqueEmail("admin")).Scan(&admin); err != nil {
		t.Fatal(err)
	}
	// "Seen" a minute ago; bookings before it do not count.
	if _, err := pool.Exec(ctx, `UPDATE users SET bookings_seen_at = NOW() - INTERVAL '1 minute' WHERE id = $1`, u); err != nil {
		t.Fatal(err)
	}
	ins := func(creator int64, typ string, amount int64, ago time.Duration) {
		t.Helper()
		_, err := pool.Exec(ctx, `
			INSERT INTO transactions (user_id, amount, description, type, created_by_user_id, created_at)
			VALUES ($1, $2, 'x', $3, $4, NOW() - $5::interval)`, u, amount, typ, creator, ago.String())
		if err != nil {
			t.Fatal(err)
		}
	}
	ins(kiosk, "purchase", -300, 10*time.Second)
	ins(admin, "deposit", 1000, 20*time.Second)
	ins(admin, "cancellation", 300, 5*time.Second)
	ins(u, "custom", -100, 15*time.Second)      // own booking: no notice
	ins(kiosk, "purchase", -999, 2*time.Minute) // before bookings_seen_at: no notice

	notes, err := store.ListUnseenForeignBookings(ctx, pool, u, 50)
	if err != nil {
		t.Fatal(err)
	}
	if len(notes) != 3 {
		t.Fatalf("got %d notices, want 3: %+v", len(notes), notes)
	}
	if notes[0].Type != "cancellation" || notes[1].Type != "purchase" || notes[2].Type != "deposit" {
		t.Errorf("order/types wrong: %s %s %s", notes[0].Type, notes[1].Type, notes[2].Type)
	}
	if !notes[1].CreatorIsKiosk || notes[0].CreatorIsKiosk || !notes[0].CreatorKnown {
		t.Errorf("creator flags wrong: %+v / %+v", notes[1], notes[0])
	}

	if err := store.MarkBookingsSeen(ctx, pool, u); err != nil {
		t.Fatal(err)
	}
	notes, err = store.ListUnseenForeignBookings(ctx, pool, u, 50)
	if err != nil || len(notes) != 0 {
		t.Fatalf("after seen: %d notices, %v", len(notes), err)
	}
	if err := store.MarkBookingsSeen(ctx, pool, -1); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("unknown user: %v", err)
	}
}

func TestNewUsersStartSeen(t *testing.T) {
	pool := testdb.New(t)
	u := testdb.CreateUser(t, pool, "seen-default")
	var delta float64
	err := pool.QueryRow(context.Background(), `SELECT EXTRACT(EPOCH FROM NOW() - bookings_seen_at) FROM users WHERE id = $1`, u).Scan(&delta)
	if err != nil || delta < -1 || delta > 60 {
		t.Fatalf("bookings_seen_at not ~now: %v %v", delta, err)
	}
}

func TestStatementTotals(t *testing.T) {
	pool := testdb.New(t)
	ctx := context.Background()
	u := testdb.CreateUser(t, pool, "stmt")
	loc := time.Local
	jan := time.Date(2025, 1, 1, 0, 0, 0, 0, loc)
	feb := jan.AddDate(0, 1, 0)
	mar := feb.AddDate(0, 1, 0)

	testdb.CreateTransaction(t, pool, u, 5000, "deposit", jan.Add(-time.Hour))       // December
	testdb.CreateTransaction(t, pool, u, -300, "purchase", jan)                      // boundary: January
	testdb.CreateTransaction(t, pool, u, -200, "custom", jan.Add(48*time.Hour))      // January
	testdb.CreateTransaction(t, pool, u, 300, "cancellation", feb.Add(-time.Second)) // January
	testdb.CreateTransaction(t, pool, u, 1000, "deposit", feb.Add(time.Hour))        // February
	testdb.CreateTransaction(t, pool, u, -150, "purchase", mar)                      // March boundary

	got, err := store.GetStatementTotals(ctx, pool, u, jan, feb)
	if err != nil {
		t.Fatal(err)
	}
	want := store.StatementTotals{Purchases: -300, Custom: -200, Deposits: 0, Cancellations: 300, Net: -200, Count: 3}
	if got != want {
		t.Errorf("january totals = %+v, want %+v", got, want)
	}
	closing, err := store.GetBalanceAsOf(ctx, pool, u, feb)
	if err != nil || closing != 4800 {
		t.Errorf("closing balance january = %d, %v; want 4800", closing, err)
	}
	closing, _ = store.GetBalanceAsOf(ctx, pool, u, mar)
	if closing != 5800 {
		t.Errorf("closing balance february = %d, want 5800", closing)
	}
	txns, err := store.ListTransactionsInRange(ctx, pool, u, jan, feb)
	if err != nil || len(txns) != 3 || txns[0].Amount != -300 {
		t.Errorf("range list: %d %v", len(txns), err)
	}
}
