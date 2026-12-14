package jobs

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/schliz/deckel/internal/model"
	"github.com/schliz/deckel/internal/store"
	"github.com/schliz/deckel/internal/testdb"
)

func at(y int, m time.Month, d, h int) time.Time { return time.Date(y, m, d, h, 0, 0, 0, Location) }

// dueCase is one row of the due-logic tables. last is the zero time for
// "never ran".
type dueCase struct {
	name string
	now  time.Time
	last time.Time
	want bool
}

func runDueCases(t *testing.T, due func(now, last time.Time, hasLast bool) bool, cases []dueCase) {
	t.Helper()
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := due(c.now, c.last, !c.last.IsZero()); got != c.want {
				t.Errorf("due(now=%v, last=%v) = %v, want %v", c.now, c.last, got, c.want)
			}
		})
	}
}

func at2(y int, m time.Month, d, h, min int) time.Time {
	return time.Date(y, m, d, h, min, 0, 0, Location)
}

func TestAnonymizeDueCatchUp(t *testing.T) {
	on := &model.Settings{AutoAnonymizeEnabled: true, AnonymizeAfterMonths: 36}
	runDueCases(t, func(now, last time.Time, has bool) bool { return AnonymizeDue(on, now, last, has) }, []dueCase{
		{"never ran", at(2026, 12, 14, 3), time.Time{}, true},
		{"ran earlier today", at(2026, 12, 14, 3), at(2026, 12, 14, 1), false},
		{"ran yesterday", at(2026, 12, 14, 3), at(2026, 12, 13, 23), true},
		{"missed days: caught up at next tick", at(2026, 12, 14, 3), at(2026, 12, 10, 3), true},
		{"just after midnight, ran 23:59 yesterday", at2(2026, 12, 14, 0, 1), at2(2026, 12, 13, 23, 59), true},
		{"ran exactly at midnight", at2(2026, 12, 14, 5, 0), at2(2026, 12, 14, 0, 0), false},
		// 2026-03-29: Berlin jumps 02:00 -> 03:00; 2026-10-25: 03:00 -> 02:00.
		{"DST spring: ran before midnight", at2(2026, 3, 29, 3, 30), at2(2026, 3, 28, 23, 30), true},
		{"DST spring: ran after midnight", at2(2026, 3, 29, 4, 0), at2(2026, 3, 29, 0, 30), false},
		{"DST autumn: ran in first 02:30", at2(2026, 10, 25, 4, 0), at2(2026, 10, 25, 0, 30), false},
		{"DST autumn: ran day before", at2(2026, 10, 25, 4, 0), at2(2026, 10, 24, 23, 0), true},
	})
	for name, s := range map[string]*model.Settings{
		"disabled": {AnonymizeAfterMonths: 36},
		"months=0": {AutoAnonymizeEnabled: true},
	} {
		if AnonymizeDue(s, at(2026, 12, 14, 3), time.Time{}, false) {
			t.Errorf("%s: not due", name)
		}
	}
}

func TestRemindersDueWeekly(t *testing.T) {
	// 2026-12-14 is a Monday; 2026-12-20 a Sunday; 2026-03-29 and
	// 2026-10-25 are the DST Sundays.
	weekly := func(day int) *model.Settings {
		return &model.Settings{ReminderSchedule: "weekly", ReminderWeekday: day}
	}
	cases := []struct {
		dueCase
		weekday int
	}{
		{dueCase{"on day, never ran", at(2026, 12, 14, 8), time.Time{}, true}, 1},
		{dueCase{"on day, ran last week", at(2026, 12, 14, 8), at(2026, 12, 7, 8), true}, 1},
		{dueCase{"on day, already ran today", at(2026, 12, 14, 10), at(2026, 12, 14, 8), false}, 1},
		{dueCase{"missed monday, caught up Wednesday", at(2026, 12, 16, 8), at(2026, 12, 7, 8), true}, 1},
		{dueCase{"missed monday, caught up Sunday (6 days)", at(2026, 12, 20, 23), at(2026, 12, 7, 8), true}, 1},
		{dueCase{"ran Monday, Wednesday tick: not due", at(2026, 12, 16, 8), at(2026, 12, 14, 8), false}, 1},
		{dueCase{"never ran, not on day: no retroactive run", at(2026, 12, 16, 8), time.Time{}, false}, 1},
		{dueCase{"never ran, schedule day not yet today", at(2026, 12, 14, 8), time.Time{}, false}, 2},
		{dueCase{"never ran, on day", at(2026, 12, 15, 8), time.Time{}, true}, 2},
		{dueCase{"sunday maps to 7", at(2026, 12, 20, 8), time.Time{}, true}, 7},
		{dueCase{"wraparound: sunday schedule, Monday tick, missed", at(2026, 12, 14, 8), at(2026, 12, 6, 9), true}, 7},
		{dueCase{"wraparound: sunday schedule, ran Sunday, Monday tick", at(2026, 12, 14, 8), at(2026, 12, 13, 9), false}, 7},
		{dueCase{"wraparound: friday schedule, Monday tick, missed", at(2026, 12, 14, 8), at(2026, 12, 4, 9), true}, 5},
		{dueCase{"wraparound: friday schedule, Monday tick, never ran", at(2026, 12, 14, 8), time.Time{}, false}, 5},
		{dueCase{"weekday crosses year boundary", at(2027, 1, 1, 8), at(2026, 12, 25, 9), true}, 4}, // Thursday
		{dueCase{"DST spring sunday, ran last sunday", at2(2026, 3, 29, 3, 30), at(2026, 3, 22, 12), true}, 7},
		{dueCase{"DST spring sunday, ran just after midnight", at2(2026, 3, 29, 4, 0), at2(2026, 3, 29, 0, 10), false}, 7},
		{dueCase{"DST autumn sunday, ran in first 02:xx", at2(2026, 10, 25, 5, 0), at2(2026, 10, 25, 2, 30), false}, 7},
		{dueCase{"DST autumn sunday, ran last sunday", at2(2026, 10, 25, 5, 0), at(2026, 10, 18, 12), true}, 7},
		{dueCase{"DST: Monday after spring sunday, missed sunday", at(2026, 3, 30, 8), at(2026, 3, 22, 12), true}, 7},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := RemindersDue(weekly(c.weekday), c.now, c.last, !c.last.IsZero()); got != c.want {
				t.Errorf("got %v, want %v", got, c.want)
			}
		})
	}
	if RemindersDue(&model.Settings{ReminderSchedule: "off", ReminderWeekday: 1}, at(2026, 12, 14, 8), time.Time{}, false) {
		t.Error("off: never due")
	}
	if RemindersDue(weekly(0), at(2026, 12, 14, 8), time.Time{}, false) {
		t.Error("invalid weekday: not due")
	}
}

func TestRemindersDueMonthly(t *testing.T) {
	monthly := func(day int) *model.Settings {
		return &model.Settings{ReminderSchedule: "monthly", ReminderMonthday: day}
	}
	cases := []struct {
		dueCase
		day int
	}{
		{dueCase{"on day, never ran", at(2026, 12, 14, 8), time.Time{}, true}, 14},
		{dueCase{"on day, ran last month", at(2026, 12, 14, 8), at(2026, 11, 14, 8), true}, 14},
		{dueCase{"already ran this month on the day", at(2026, 12, 14, 18), at(2026, 12, 14, 8), false}, 14},
		{dueCase{"missed day, caught up later same month", at(2026, 12, 20, 8), at(2026, 11, 14, 8), true}, 14},
		{dueCase{"caught up on last day of month", at(2026, 12, 31, 23), at(2026, 11, 14, 8), true}, 14},
		{dueCase{"ran (caught up) this month, later tick", at(2026, 12, 31, 23), at(2026, 12, 20, 8), false}, 14},
		{dueCase{"before the monthday: previous occurrence not caught up", at(2026, 12, 10, 8), at(2026, 10, 14, 8), false}, 14},
		{dueCase{"missed whole month: not run late in the next month", at(2027, 1, 3, 8), at(2026, 11, 14, 8), false}, 14},
		{dueCase{"never ran, after the day", at(2026, 12, 20, 8), time.Time{}, false}, 14},
		{dueCase{"never ran, before the day", at(2026, 12, 10, 8), time.Time{}, false}, 14},
		{dueCase{"monthday 1, month boundary", at(2027, 1, 1, 0), at(2026, 12, 1, 8), true}, 1},
		{dueCase{"monthday 1, ran on the 1st", at(2027, 1, 15, 0), at(2027, 1, 1, 8), false}, 1},
		{dueCase{"monthday 28 in February (28 days)", at(2027, 2, 28, 8), at(2027, 1, 28, 8), true}, 28},
		{dueCase{"monthday 28 in February leap year", at(2028, 2, 28, 8), time.Time{}, true}, 28},
		{dueCase{"monthday 28, 27th: not yet", at(2027, 2, 27, 8), time.Time{}, false}, 28},
		{dueCase{"monthday 28, 1st of March: February occurrence not caught up", at(2027, 3, 1, 8), at(2027, 1, 28, 8), false}, 28},
		{dueCase{"monthday 28 caught up on the 31st", at(2026, 12, 31, 8), at(2026, 11, 28, 8), true}, 28},
		{dueCase{"day before DST switch, on day", at2(2026, 3, 28, 3, 30), at(2026, 2, 28, 8), true}, 28},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := RemindersDue(monthly(c.day), c.now, c.last, !c.last.IsZero()); got != c.want {
				t.Errorf("got %v, want %v", got, c.want)
			}
		})
	}
	if RemindersDue(monthly(29), at(2026, 12, 29, 8), time.Time{}, false) {
		t.Error("monthday > 28 invalid: not due")
	}
}

func TestStatementsDueAndPeriod(t *testing.T) {
	s := &model.Settings{StatementEmailEnabled: true}
	runDueCases(t, func(now, last time.Time, has bool) bool { return StatementsDue(s, now, last, has) }, []dueCase{
		{"1st, last run previous month", at(2027, 1, 1, 4), at(2026, 12, 1, 4), true},
		{"1st, already ran", at(2027, 1, 1, 5), at(2027, 1, 1, 4), false},
		{"1st, never ran", at(2027, 1, 1, 4), time.Time{}, true},
		{"2nd, never ran: no retroactive run", at(2027, 1, 2, 4), time.Time{}, false},
		{"missed the 1st, caught up on the 2nd", at(2027, 1, 2, 4), at(2026, 12, 1, 4), true},
		{"caught up on the last day", at(2026, 12, 31, 23), at(2026, 11, 1, 4), true},
		{"caught up already, later tick", at(2027, 1, 15, 4), at(2027, 1, 2, 4), false},
		{"month skipped entirely, next month's run is due", at(2027, 2, 1, 4), at(2026, 12, 1, 4), true},
		{"31-day month boundary", at(2026, 12, 1, 0), at(2026, 11, 30, 23), true},
		{"DST autumn month, 1st", at(2026, 10, 1, 4), at(2026, 9, 1, 4), true},
		{"DST March: 1st ran, 29th tick", at2(2026, 3, 29, 4, 0), at(2026, 3, 1, 4), false},
	})
	if StatementsDue(&model.Settings{}, at(2027, 1, 1, 4), time.Time{}, false) {
		t.Error("disabled")
	}

	first := at(2027, 1, 1, 4)
	from, to := PreviousMonth(first)
	if !from.Equal(at(2026, 12, 1, 0)) || !to.Equal(at(2027, 1, 1, 0)) {
		t.Errorf("period = %v .. %v", from, to)
	}
	// Mid-year and March (28-day February behind it).
	from, to = PreviousMonth(at(2026, 3, 1, 5))
	if from.Month() != time.February || !to.Equal(at(2026, 3, 1, 0)) {
		t.Errorf("period = %v .. %v", from, to)
	}
	// A catch-up run late in the month still covers the month before the
	// occurrence (the 1st), not the month before "now".
	from, to = PreviousMonth(StatementOccurrence(at(2027, 1, 20, 4)))
	if !from.Equal(at(2026, 12, 1, 0)) || !to.Equal(at(2027, 1, 1, 0)) {
		t.Errorf("catch-up period = %v .. %v", from, to)
	}
}

func TestStatementBody(t *testing.T) {
	l := store.StatementLine{User: model.User{GivenName: "Anna", FullName: "Anna Muster"},
		Purchases: -1230, Deposits: 2000, Count: 4, ClosingCents: 770}
	body := StatementBody(l, at(2026, 5, 1, 0), "K4-Bar")
	for _, want := range []string{"Hallo Anna", "Mai 2026", "(K4-Bar)", "Käufe", "-12,30", "Endsaldo", "7,70"} {
		if !strings.Contains(body, want) {
			t.Errorf("body lacks %q:\n%s", want, body)
		}
	}
	if strings.Contains(body, "Sonstiges") {
		t.Error("zero 'other' line should be omitted")
	}
}

// testScheduler returns a scheduler with a controllable clock and one
// counting job that is due once per calendar day.
func testScheduler(t *testing.T, name string, now *time.Time, runs *atomic.Int32, hook func()) *Scheduler {
	t.Helper()
	pool := testdb.New(t)
	return &Scheduler{
		Store: store.New(pool),
		Now:   func() time.Time { return *now },
		Jobs: []Job{{
			Name: name,
			Due: func(_ *model.Settings, now, last time.Time, hasLast bool) bool {
				occ, ok := DailyOccurrence(now)
				return catchUpDue(now, last, hasLast, occ, ok)
			},
			Run: func(ctx context.Context, _ *store.Store, _ *model.Settings, _ time.Time) error {
				runs.Add(1)
				if hook != nil {
					hook()
				}
				return nil
			},
		}},
	}
}

func TestSchedulerRunsOncePerPeriod(t *testing.T) {
	name := fmt.Sprintf("test_once_%d", time.Now().UnixNano())
	now := at(2026, 12, 14, 9)
	var runs atomic.Int32
	s := testScheduler(t, name, &now, &runs, nil)
	ctx := context.Background()

	s.RunOnce(ctx)
	s.RunOnce(ctx)
	now = now.Add(5 * time.Hour) // same day
	s.RunOnce(ctx)
	if runs.Load() != 1 {
		t.Fatalf("runs = %d after three ticks on one day, want 1", runs.Load())
	}
	now = at(2026, 12, 15, 0)
	s.RunOnce(ctx)
	if runs.Load() != 2 {
		t.Fatalf("runs = %d after the next day, want 2", runs.Load())
	}
}

func TestSchedulerFailedJobIsRetried(t *testing.T) {
	name := fmt.Sprintf("test_fail_%d", time.Now().UnixNano())
	now := at(2026, 12, 14, 9)
	var runs atomic.Int32
	s := testScheduler(t, name, &now, &runs, nil)
	fail := true
	run := s.Jobs[0].Run
	s.Jobs[0].Run = func(ctx context.Context, st *store.Store, set *model.Settings, n time.Time) error {
		_ = run(ctx, st, set, n)
		if fail {
			return fmt.Errorf("boom")
		}
		return nil
	}
	s.RunOnce(context.Background())
	fail = false
	s.RunOnce(context.Background())
	s.RunOnce(context.Background())
	if runs.Load() != 2 {
		t.Fatalf("runs = %d, want 2 (failure retried once, success not repeated)", runs.Load())
	}
}

func TestSchedulerAdvisoryLockSkipsConcurrentRun(t *testing.T) {
	name := fmt.Sprintf("test_lock_%d", time.Now().UnixNano())
	now := at(2026, 12, 14, 9)
	var runs atomic.Int32
	inJob := make(chan struct{})
	release := make(chan struct{})
	a := testScheduler(t, name, &now, &runs, func() {
		close(inJob)
		<-release
	})
	b := testScheduler(t, name, &now, &runs, nil) // "second replica", own pool

	var wg sync.WaitGroup
	wg.Add(1)
	go func() { defer wg.Done(); a.RunOnce(context.Background()) }()
	<-inJob

	b.RunOnce(context.Background()) // lock held by a: must skip
	if runs.Load() != 1 {
		t.Fatalf("second replica ran the job concurrently (runs=%d)", runs.Load())
	}
	close(release)
	wg.Wait()

	b.RunOnce(context.Background()) // a finished and recorded the run: still not due
	if runs.Load() != 1 {
		t.Fatalf("job ran again after completion (runs=%d)", runs.Load())
	}
}

func TestSchedulerRunStopsOnCancel(t *testing.T) {
	now := at(2026, 12, 14, 9)
	var runs atomic.Int32
	s := testScheduler(t, fmt.Sprintf("test_cancel_%d", time.Now().UnixNano()), &now, &runs, nil)
	s.InitialDelay = time.Hour
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { s.Run(ctx); close(done) }()
	cancel()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("Run did not return after cancel")
	}
	if runs.Load() != 0 {
		t.Error("job ran despite cancel before first tick")
	}
}

func TestSchedulerCatchUpMissedPeriod(t *testing.T) {
	name := fmt.Sprintf("test_catchup_%d", time.Now().UnixNano())
	now := at(2026, 12, 1, 4) // 1st: statements run on time
	var runs atomic.Int32
	s := testScheduler(t, name, &now, &runs, nil)
	s.Jobs[0].Due = func(_ *model.Settings, now, last time.Time, hasLast bool) bool {
		return StatementsDue(&model.Settings{StatementEmailEnabled: true}, now, last, hasLast)
	}
	ctx := context.Background()

	s.RunOnce(ctx)
	if runs.Load() != 1 {
		t.Fatalf("runs = %d on the 1st, want 1", runs.Load())
	}
	// Process down on 2027-01-01; comes back on the 3rd: caught up once.
	now = at(2027, 1, 3, 9)
	s.RunOnce(ctx)
	s.RunOnce(ctx)
	if runs.Load() != 2 {
		t.Fatalf("runs = %d after catch-up on the 3rd, want 2", runs.Load())
	}
	now = at(2027, 1, 31, 9)
	s.RunOnce(ctx)
	if runs.Load() != 2 {
		t.Fatalf("runs = %d later in the same month, want 2", runs.Load())
	}
	now = at(2027, 2, 1, 0)
	s.RunOnce(ctx)
	if runs.Load() != 3 {
		t.Fatalf("runs = %d on the next 1st, want 3", runs.Load())
	}
}
