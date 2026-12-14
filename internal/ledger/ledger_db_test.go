package ledger_test

import (
	"context"
	"errors"
	"fmt"
	"math/rand"
	"os"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"

	"github.com/schliz/deckel/internal/ledger"
	"github.com/schliz/deckel/internal/model"
	"github.com/schliz/deckel/internal/store"
	"github.com/schliz/deckel/migrations"
)

// newTestStore creates an isolated schema in the database given by
// DECKEL_TEST_DATABASE_URL, migrates it and returns a Store on it.
func newTestStore(t *testing.T) *store.Store {
	t.Helper()
	url := os.Getenv("DECKEL_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("DECKEL_TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	schema := fmt.Sprintf("t_%d", rand.Int63())

	admin, err := pgxpool.New(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := admin.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}

	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		t.Fatal(err)
	}
	cfg.ConnConfig.RuntimeParams["search_path"] = schema
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}

	db := stdlib.OpenDB(*cfg.ConnConfig)
	goose.SetBaseFS(migrations.FS)
	if err := goose.SetDialect("postgres"); err != nil {
		t.Fatal(err)
	}
	if err := goose.Up(db, "."); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	_ = db.Close()

	t.Cleanup(func() {
		pool.Close()
		_, _ = admin.Exec(ctx, "DROP SCHEMA "+schema+" CASCADE")
		admin.Close()
	})
	return store.New(pool)
}

func mkUser(t *testing.T, st *store.Store, email string, mutate func(*model.User)) *model.User {
	t.Helper()
	u := &model.User{Email: email, FullName: email, GivenName: "G", FamilyName: "F", IsActive: true}
	if mutate != nil {
		mutate(u)
	}
	out, err := store.CreateUser(context.Background(), st.DB(), u)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func mkItem(t *testing.T, st *store.Store, price int64) *model.Item {
	t.Helper()
	ctx := context.Background()
	cat, err := store.CreateCategory(ctx, st.DB(), "Drinks")
	if err != nil {
		t.Fatal(err)
	}
	item, err := store.CreateItem(ctx, st.DB(), &model.Item{CategoryID: cat.ID, Name: "Bier", PriceBarteamer: price, PriceHelfer: price})
	if err != nil {
		t.Fatal(err)
	}
	return item
}

func setLimit(t *testing.T, st *store.Store, enabled bool, limit int64) {
	t.Helper()
	ctx := context.Background()
	s, err := store.GetSettings(ctx, st.DB())
	if err != nil {
		t.Fatal(err)
	}
	s.HardLimitEnabled, s.HardSpendingLimit, s.MaxItemQuantity, s.CancellationMinutes = enabled, limit, 10, 30
	if err := store.UpdateSettings(ctx, st.DB(), s); err != nil {
		t.Fatal(err)
	}
}

func kind(err error) ledger.Kind {
	var le *ledger.Error
	if errors.As(err, &le) {
		return le.Kind
	}
	return 0
}

func TestPlaceOrderSpendingLimit(t *testing.T) {
	st := newTestStore(t)
	svc := ledger.New(st)
	ctx := context.Background()
	setLimit(t, st, true, 2000)
	item := mkItem(t, st, 500)
	u := mkUser(t, st, "a@x", nil)
	actor := ledger.Actor{ID: u.ID}

	order := func(qty int) (*ledger.Booking, error) {
		return svc.PlaceOrder(ctx, ledger.OrderInput{Actor: actor, TargetUserID: u.ID, ItemID: item.ID, Quantity: qty})
	}

	if b, err := order(3); err != nil || b.NewBalance != -1500 {
		t.Fatalf("3 beers: %v %+v", err, b)
	}
	// 500 more lands exactly on -2000: allowed.
	if b, err := order(1); err != nil || b.NewBalance != -2000 {
		t.Fatalf("land on limit: %v %+v", err, b)
	}
	// Anything further is blocked.
	if _, err := order(1); kind(err) != ledger.Invalid {
		t.Fatalf("past limit: %v", err)
	}
}

func TestPlaceOrderOvershootRejected(t *testing.T) {
	st := newTestStore(t)
	svc := ledger.New(st)
	ctx := context.Background()
	setLimit(t, st, true, 2000)
	item := mkItem(t, st, 500)
	u := mkUser(t, st, "a@x", nil)

	// 5 x 500 = 2500 > 2000 although the balance (0) is above the limit.
	_, err := svc.PlaceOrder(ctx, ledger.OrderInput{Actor: ledger.Actor{ID: u.ID}, TargetUserID: u.ID, ItemID: item.ID, Quantity: 5})
	if kind(err) != ledger.Invalid {
		t.Fatalf("overshoot: %v", err)
	}
}

func TestIdempotentOrder(t *testing.T) {
	st := newTestStore(t)
	svc := ledger.New(st)
	ctx := context.Background()
	setLimit(t, st, false, 0)
	item := mkItem(t, st, 300)
	u := mkUser(t, st, "a@x", nil)
	key := ledger.NewKey()

	in := ledger.OrderInput{Actor: ledger.Actor{ID: u.ID}, TargetUserID: u.ID, ItemID: item.ID, Quantity: 1, Key: key}
	var wg sync.WaitGroup
	results := make([]*ledger.Booking, 4)
	errs := make([]error, 4)
	for i := range results {
		wg.Add(1)
		go func() {
			defer wg.Done()
			results[i], errs[i] = svc.PlaceOrder(ctx, in)
		}()
	}
	wg.Wait()

	replays := 0
	var id int64
	for i := range results {
		if errs[i] != nil {
			t.Fatalf("request %d: %v", i, errs[i])
		}
		if results[i].Replayed {
			replays++
		}
		if id == 0 {
			id = results[i].Transaction.ID
		} else if results[i].Transaction.ID != id {
			t.Errorf("replay returned a different transaction")
		}
	}
	if replays != 3 {
		t.Errorf("replays = %d, want 3", replays)
	}
	bal, _ := store.GetUserBalance(ctx, st.DB(), u.ID)
	if bal != -300 {
		t.Errorf("balance = %d, want -300 (booked once)", bal)
	}

	// A rejected booking must not burn its key.
	setLimit(t, st, true, 100)
	key2 := ledger.NewKey()
	in2 := ledger.OrderInput{Actor: ledger.Actor{ID: u.ID}, TargetUserID: u.ID, ItemID: item.ID, Quantity: 1, Key: key2}
	if _, err := svc.PlaceOrder(ctx, in2); kind(err) != ledger.Invalid {
		t.Fatalf("expected limit rejection, got %v", err)
	}
	setLimit(t, st, false, 0)
	if b, err := svc.PlaceOrder(ctx, in2); err != nil || b.Replayed {
		t.Fatalf("retry with same key after rejection: %v %+v", err, b)
	}
}

func TestKioskTargetRules(t *testing.T) {
	st := newTestStore(t)
	svc := ledger.New(st)
	ctx := context.Background()
	setLimit(t, st, false, 0)
	item := mkItem(t, st, 100)
	kiosk := mkUser(t, st, "k@x", func(u *model.User) { u.IsKiosk = true })
	inactive := mkUser(t, st, "i@x", func(u *model.User) { u.IsActive = false })
	member := mkUser(t, st, "m@x", nil)
	actor := ledger.Actor{ID: kiosk.ID, IsKiosk: true}

	for _, target := range []*model.User{inactive, kiosk} {
		_, err := svc.PlaceOrder(ctx, ledger.OrderInput{Actor: actor, TargetUserID: target.ID, ItemID: item.ID, Quantity: 1, Kiosk: true})
		if kind(err) != ledger.Invalid {
			t.Errorf("target %s: %v", target.Email, err)
		}
	}
	if _, err := svc.PlaceOrder(ctx, ledger.OrderInput{Actor: actor, TargetUserID: member.ID, ItemID: item.ID, Quantity: 1, Kiosk: true}); err != nil {
		t.Errorf("member target: %v", err)
	}
	if _, err := svc.PlaceOrder(ctx, ledger.OrderInput{Actor: actor, TargetUserID: 99999, ItemID: item.ID, Quantity: 1, Kiosk: true}); kind(err) != ledger.NotFound {
		t.Errorf("missing target: %v", err)
	}
}

func TestDepositAndCancelConflict(t *testing.T) {
	st := newTestStore(t)
	svc := ledger.New(st)
	ctx := context.Background()
	setLimit(t, st, false, 0)
	admin := mkUser(t, st, "adm@x", func(u *model.User) { u.IsAdmin = true })
	kiosk := mkUser(t, st, "k@x", func(u *model.User) { u.IsKiosk = true })
	u := mkUser(t, st, "a@x", nil)
	actor := ledger.Actor{ID: admin.ID, IsAdmin: true}

	if _, err := svc.Deposit(ctx, ledger.DepositInput{Actor: actor, TargetUserID: kiosk.ID, Cents: 100, Note: "x"}); kind(err) != ledger.Forbidden {
		t.Fatalf("deposit to kiosk: %v", err)
	}
	b, err := svc.Deposit(ctx, ledger.DepositInput{Actor: actor, TargetUserID: u.ID, Cents: 1000, Note: "x"})
	if err != nil || b.NewBalance != 1000 {
		t.Fatalf("deposit: %v %+v", err, b)
	}

	// Concurrent cancellation: exactly one succeeds, the other gets Conflict.
	var wg sync.WaitGroup
	errs := make([]error, 2)
	for i := range errs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, errs[i] = svc.Cancel(ctx, ledger.CancelInput{Actor: actor, TxnID: b.Transaction.ID, Mode: ledger.ModeAdmin})
		}()
	}
	wg.Wait()
	ok, conflict := 0, 0
	for _, err := range errs {
		switch {
		case err == nil:
			ok++
		case kind(err) == ledger.Conflict:
			conflict++
		default:
			t.Errorf("unexpected error: %v", err)
		}
	}
	if ok != 1 || conflict != 1 {
		t.Errorf("ok=%d conflict=%d", ok, conflict)
	}
	if bal, _ := store.GetUserBalance(ctx, st.DB(), u.ID); bal != 0 {
		t.Errorf("balance after cancel = %d", bal)
	}
}

func TestAuditAndBatchSession(t *testing.T) {
	st := newTestStore(t)
	ctx := context.Background()
	admin := mkUser(t, st, "adm@x", nil)

	id := int64(7)
	if err := store.InsertAuditEvent(ctx, st.DB(), store.AuditEvent{
		ActorUserID: &admin.ID, ActorEmail: admin.Email, Action: "x.y", TargetType: "user", TargetID: &id,
		Details: map[string]any{"k": "v"},
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.InsertAuditEvent(ctx, st.DB(), store.AuditEvent{ActorEmail: "sys", Action: "z"}); err != nil {
		t.Fatal(err)
	}
	evs, total, err := store.ListAuditEvents(ctx, st.DB(), 10, 0)
	if err != nil || total != 2 || len(evs) != 2 || evs[1].Details["k"] != "v" || evs[0].TargetID != nil {
		t.Fatalf("list: %v total=%d %+v", err, total, evs)
	}

	if err := store.SaveMenuBatchSession(ctx, st.DB(), "tok", admin.ID, []byte(`{"a":1}`)); err != nil {
		t.Fatal(err)
	}
	if _, err := store.TakeMenuBatchSession(ctx, st.DB(), "tok", admin.ID+1); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("other user must not take the session: %v", err)
	}
	if p, err := store.TakeMenuBatchSession(ctx, st.DB(), "tok", admin.ID); err != nil || string(p) != `{"a": 1}` {
		t.Errorf("take: %v %q", err, p)
	}
	if _, err := store.TakeMenuBatchSession(ctx, st.DB(), "tok", admin.ID); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("second take must fail: %v", err)
	}
}
