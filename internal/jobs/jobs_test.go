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

func TestAnonymizeDue(t *testing.T) {
	on := &model.Settings{AutoAnonymizeEnabled: true, AnonymizeAfterMonths: 36}
	now := at(2026, 12, 14, 3)
	if !AnonymizeDue(on, now, time.Time{}, false) {
		t.Error("never ran: due")
	}
	if AnonymizeDue(on, now, at(2026, 12, 14, 1), true) {
		t.Error("ran earlier today: not due")
	}
	if !AnonymizeDue(on, now, at(2026, 12, 13, 23), true) {
		t.Error("ran yesterday: due")
	}
	if AnonymizeDue(&model.Settings{AnonymizeAfterMonths: 36}, now, time.Time{}, false) {
		t.Error("disabled: not due")
	}
	if AnonymizeDue(&model.Settings{AutoAnonymizeEnabled: true}, now, time.Time{}, false) {
		t.Error("months=0: not due")
	}
}

func TestRemindersDue(t *testing.T) {
	// 2026-12-14 is a Monday, 2026-12-20 a Sunday.
	mon, sun := at(2026, 12, 14, 8), at(2026, 12, 20, 8)
	weekly := func(day int) *model.Settings {
		return &model.Settings{ReminderSchedule: "weekly", ReminderWeekday: day}
	}

	if !RemindersDue(weekly(1), mon, time.Time{}, false) {
		t.Error("monday schedule on monday: due")
	}
	if RemindersDue(weekly(2), mon, time.Time{}, false) {
		t.Error("tuesday schedule on monday: not due")
	}
	if !RemindersDue(weekly(7), sun, time.Time{}, false) {
		t.Error("sunday (time.Weekday 0) must map to 7")
	}
	if RemindersDue(weekly(1), mon.Add(2*time.Hour), mon, true) {
		t.Error("already ran today: not due")
	}
	if !RemindersDue(weekly(1), mon, mon.AddDate(0, 0, -7), true) {
		t.Error("ran last week: due")
	}

	monthly := &model.Settings{ReminderSchedule: "monthly", ReminderMonthday: 14}
	if !RemindersDue(monthly, mon, time.Time{}, false) || RemindersDue(monthly, mon.AddDate(0, 0, 1), time.Time{}, false) {
		t.Error("monthly day matching")
	}
	if RemindersDue(&model.Settings{ReminderSchedule: "off", ReminderWeekday: 1}, mon, time.Time{}, false) {
		t.Error("off: never due")
	}
}

func TestStatementsDueAndPeriod(t *testing.T) {
	s := &model.Settings{StatementEmailEnabled: true}
	first := at(2027, 1, 1, 4)
	if !StatementsDue(s, first, at(2026, 12, 1, 4), true) {
		t.Error("1st, last run previous month: due")
	}
	if StatementsDue(s, first.Add(time.Hour), first, true) {
		t.Error("already ran on the 1st")
	}
	if StatementsDue(s, at(2027, 1, 2, 4), time.Time{}, false) {
		t.Error("2nd: not due")
	}
	if StatementsDue(&model.Settings{}, first, time.Time{}, false) {
		t.Error("disabled")
	}
	from, to := PreviousMonth(first)
	if !from.Equal(at(2026, 12, 1, 0)) || !to.Equal(at(2027, 1, 1, 0)) {
		t.Errorf("period = %v .. %v", from, to)
	}
	// Mid-year and March (28-day February behind it).
	from, to = PreviousMonth(at(2026, 3, 1, 5))
	if from.Month() != time.February || !to.Equal(at(2026, 3, 1, 0)) {
		t.Errorf("period = %v .. %v", from, to)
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
				return onDayDue(now, last, hasLast, true)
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
