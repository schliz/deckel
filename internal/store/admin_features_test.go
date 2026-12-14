package store_test

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/schliz/deckel/internal/model"
	"github.com/schliz/deckel/internal/store"
	"github.com/schliz/deckel/internal/testdb"
)

func TestNormalizeUserListInputs(t *testing.T) {
	if store.NormalizeUserFilter("kiosk") != "kiosk" || store.NormalizeUserFilter("1=1") != "all" || store.NormalizeUserFilter("") != "all" {
		t.Error("filter whitelist")
	}
	for _, c := range []struct{ sort, dir, wantSort, wantDir string }{
		{"name", "desc", "name", "desc"},
		{"created", "", "created", "asc"},
		{"balance", "DESC", "balance", "asc"}, // case-sensitive whitelist
		{"u.password", "desc", "balance", "asc"},
		{"", "", "balance", "asc"},
	} {
		s, d := store.NormalizeUserSort(c.sort, c.dir)
		if s != c.wantSort || d != c.wantDir {
			t.Errorf("NormalizeUserSort(%q,%q) = %q,%q want %q,%q", c.sort, c.dir, s, d, c.wantSort, c.wantDir)
		}
	}
	if got := store.EscapeLike(`50%_off\x`); got != `50\%\_off\\x` {
		t.Errorf("EscapeLike = %q", got)
	}
}

func TestSearchUsersWithBalance(t *testing.T) {
	pool := testdb.New(t)
	ctx := context.Background()
	tag := fmt.Sprintf("zq%d", time.Now().UnixNano())

	mk := func(name string, barteamer, active, kiosk bool, balance int64) int64 {
		var id int64
		err := pool.QueryRow(ctx, `INSERT INTO users (email, full_name, given_name, family_name, is_active, is_barteamer, is_kiosk)
			VALUES ($1,$2,'G','F',$3,$4,$5) RETURNING id`,
			testdb.UniqueEmail(tag), tag+" "+name, active, barteamer, kiosk).Scan(&id)
		if err != nil {
			t.Fatal(err)
		}
		if balance != 0 {
			testdb.CreateTransaction(t, pool, id, balance, "deposit", time.Time{})
		}
		return id
	}
	anna := mk("Anna", true, true, false, 5000)
	bert := mk("Bert", false, true, false, -300)
	cleo := mk("Cleo", false, false, false, -2500)
	kiosk := mk("Kiosk", false, true, true, 0)
	wild := mk("100%_Fan", false, true, false, 0) // wildcard characters in the name

	run := func(q store.UserListQuery) []int64 {
		t.Helper()
		if q.Limit == 0 {
			q.Limit = 50
		}
		if q.Search == "" {
			q.Search = tag
		}
		users, total, err := store.SearchUsersWithBalance(ctx, pool, q)
		if err != nil {
			t.Fatal(err)
		}
		if total != len(users) {
			t.Errorf("total %d != len %d", total, len(users))
		}
		var ids []int64
		for _, u := range users {
			ids = append(ids, u.ID)
		}
		return ids
	}
	eq := func(name string, got []int64, want ...int64) {
		t.Helper()
		if fmt.Sprint(got) != fmt.Sprint(want) {
			t.Errorf("%s: got %v, want %v", name, got, want)
		}
	}

	eq("default sort balance asc", run(store.UserListQuery{}), cleo, bert, kiosk, wild, anna)
	eq("balance desc", run(store.UserListQuery{Sort: "balance", Dir: "desc"}), anna, kiosk, wild, bert, cleo)
	eq("name asc", run(store.UserListQuery{Sort: "name", Dir: "asc"}), wild, anna, bert, cleo, kiosk) // digits sort before letters
	eq("active", run(store.UserListQuery{Filter: "active"}), bert, kiosk, wild, anna)
	eq("inactive", run(store.UserListQuery{Filter: "inactive"}), cleo)
	eq("barteamer", run(store.UserListQuery{Filter: "barteamer"}), anna)
	eq("negative", run(store.UserListQuery{Filter: "negative"}), cleo, bert)
	eq("warning", run(store.UserListQuery{Filter: "warning", WarningLimit: -1000}), cleo)
	eq("kiosk", run(store.UserListQuery{Filter: "kiosk"}), kiosk)
	eq("search case-insensitive", run(store.UserListQuery{Search: strings.ToUpper(tag) + " anna"}), anna)
	eq("literal percent", run(store.UserListQuery{Search: tag + " 100%_"}), wild)
	eq("percent alone is literal", run(store.UserListQuery{Search: tag + " %"}))
	eq("injection is data", run(store.UserListQuery{Search: "'; DROP TABLE users; --"}))
	eq("unknown filter/sort fall back", run(store.UserListQuery{Filter: "x'", Sort: "1;--", Dir: "x"}), cleo, bert, kiosk, wild, anna)

	// Pagination keeps working and reports the filtered total.
	users, total, err := store.SearchUsersWithBalance(ctx, pool, store.UserListQuery{Search: tag, Limit: 2, Offset: 2})
	if err != nil || total != 5 || len(users) != 2 {
		t.Fatalf("page 2: total=%d len=%d err=%v", total, len(users), err)
	}
}

func TestListAuditEventsByAction(t *testing.T) {
	pool := testdb.New(t)
	ctx := context.Background()
	action := fmt.Sprintf("test.action_%d", time.Now().UnixNano())
	for i := 0; i < 3; i++ {
		if err := store.InsertAuditEvent(ctx, pool, store.AuditEvent{ActorEmail: "t@x", Action: action, Details: map[string]any{"i": i}}); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.InsertAuditEvent(ctx, pool, store.AuditEvent{ActorEmail: "t@x", Action: action + "_other"}); err != nil {
		t.Fatal(err)
	}

	ev, total, err := store.ListAuditEventsByAction(ctx, pool, action, 2, 0)
	if err != nil || total != 3 || len(ev) != 2 {
		t.Fatalf("total=%d len=%d err=%v", total, len(ev), err)
	}
	if ev[0].Details["i"] != float64(2) || ev[1].Details["i"] != float64(1) {
		t.Errorf("not newest first: %v %v", ev[0].Details, ev[1].Details)
	}
	ev, _, _ = store.ListAuditEventsByAction(ctx, pool, action, 2, 2)
	if len(ev) != 1 || ev[0].Details["i"] != float64(0) {
		t.Errorf("page 2: %+v", ev)
	}
	// Empty filter lists everything (at least our 4 events).
	if _, total, _ := store.ListAuditEventsByAction(ctx, pool, "", 1, 0); total < 4 {
		t.Errorf("unfiltered total = %d", total)
	}
}

func TestJobRunsAndLock(t *testing.T) {
	pool := testdb.New(t)
	st := store.New(pool)
	ctx := context.Background()
	name := fmt.Sprintf("testjob_%d", time.Now().UnixNano())

	if _, ok, err := store.GetJobLastRun(ctx, pool, name); err != nil || ok {
		t.Fatalf("fresh job: ok=%v err=%v", ok, err)
	}
	at := time.Now().Truncate(time.Microsecond)
	if err := store.SetJobLastRun(ctx, pool, name, at); err != nil {
		t.Fatal(err)
	}
	if err := store.SetJobLastRun(ctx, pool, name, at.Add(time.Hour)); err != nil { // upsert
		t.Fatal(err)
	}
	got, ok, err := store.GetJobLastRun(ctx, pool, name)
	if err != nil || !ok || !got.Equal(at.Add(time.Hour)) {
		t.Fatalf("last run = %v ok=%v err=%v", got, ok, err)
	}

	// Exactly one of several concurrent contenders gets the lock.
	var wg sync.WaitGroup
	var mu sync.Mutex
	winners := 0
	release := make(chan struct{})
	started := make(chan struct{}, 5)
	for i := 0; i < 5; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			rel, ok, err := st.TryJobLock(ctx, name)
			if err != nil {
				t.Error(err)
				return
			}
			started <- struct{}{}
			if ok {
				mu.Lock()
				winners++
				mu.Unlock()
				<-release
				rel()
			}
		}()
	}
	for i := 0; i < 5; i++ {
		<-started
	}
	close(release)
	wg.Wait()
	if winners != 1 {
		t.Fatalf("winners = %d, want 1", winners)
	}
	// After release it can be taken again; other names are independent.
	rel, ok, err := st.TryJobLock(ctx, name)
	if err != nil || !ok {
		t.Fatalf("relock: ok=%v err=%v", ok, err)
	}
	rel2, ok2, err := st.TryJobLock(ctx, name+"_b")
	if err != nil || !ok2 {
		t.Fatalf("other job lock: ok=%v err=%v", ok2, err)
	}
	rel2()
	rel()
}

func TestMonthlyStatements(t *testing.T) {
	pool := testdb.New(t)
	ctx := context.Background()
	active := testdb.CreateUser(t, pool, "stmt")
	quiet := testdb.CreateUser(t, pool, "stmtquiet")
	from := time.Date(2020, 5, 1, 0, 0, 0, 0, time.UTC)
	to := from.AddDate(0, 1, 0)

	testdb.CreateTransaction(t, pool, active, 5000, "deposit", from.AddDate(0, -1, 3)) // before: only in closing balance
	testdb.CreateTransaction(t, pool, active, 2000, "deposit", from.AddDate(0, 0, 4))
	testdb.CreateTransaction(t, pool, active, -350, "purchase", from.AddDate(0, 0, 5))
	testdb.CreateTransaction(t, pool, active, -100, "purchase", to.AddDate(0, 0, 1)) // after: ignored
	testdb.CreateTransaction(t, pool, quiet, 100, "deposit", from.AddDate(0, -1, 0))

	lines, err := store.MonthlyStatements(ctx, pool, from, to)
	if err != nil {
		t.Fatal(err)
	}
	var found bool
	for _, l := range lines {
		if l.User.ID == quiet {
			t.Error("user without transactions in the period must be skipped")
		}
		if l.User.ID != active {
			continue
		}
		found = true
		if l.Count != 2 || l.Deposits != 2000 || l.Purchases != -350 || l.ClosingCents != 5000+2000-350 {
			t.Errorf("statement = %+v", l)
		}
	}
	if !found {
		t.Fatal("active user missing")
	}
}

func TestAutomationSettingsRoundTripAndChecks(t *testing.T) {
	pool := testdb.New(t)
	ctx := context.Background()
	orig, err := store.GetSettings(ctx, pool)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.UpdateSettings(ctx, pool, orig) })
	if orig.AutoAnonymizeEnabled || orig.ReminderSchedule != "off" || orig.StatementEmailEnabled || orig.KioskHideBalances {
		t.Errorf("defaults must be off: %+v", orig)
	}

	upd := *orig
	upd.AutoAnonymizeEnabled, upd.StatementEmailEnabled, upd.KioskHideBalances = true, true, true
	upd.ReminderSchedule, upd.ReminderWeekday, upd.ReminderMonthday, upd.ReminderLimitType = "monthly", 7, 28, "hard"
	if err := store.UpdateSettings(ctx, pool, &upd); err != nil {
		t.Fatal(err)
	}
	got, err := store.GetSettings(ctx, pool)
	if err != nil {
		t.Fatal(err)
	}
	if !got.AutoAnonymizeEnabled || !got.StatementEmailEnabled || !got.KioskHideBalances ||
		got.ReminderSchedule != "monthly" || got.ReminderWeekday != 7 || got.ReminderMonthday != 28 || got.ReminderLimitType != "hard" {
		t.Errorf("round trip: %+v", got)
	}

	for name, mutate := range map[string]func(*model.Settings){
		"schedule":  func(s *model.Settings) { s.ReminderSchedule = "daily" },
		"weekday":   func(s *model.Settings) { s.ReminderWeekday = 8 },
		"monthday":  func(s *model.Settings) { s.ReminderMonthday = 29 },
		"limittype": func(s *model.Settings) { s.ReminderLimitType = "x" },
	} {
		bad := upd
		mutate(&bad)
		if err := store.UpdateSettings(ctx, pool, &bad); err == nil {
			t.Errorf("CHECK constraint for %s not enforced", name)
		}
	}
}
