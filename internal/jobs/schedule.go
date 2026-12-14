package jobs

import (
	"time"

	_ "time/tzdata" // the runtime image has no zoneinfo

	"github.com/schliz/deckel/internal/model"
)

// Job names (keys in job_runs).
const (
	JobAnonymize  = "anonymize"
	JobReminders  = "reminders"
	JobStatements = "statements"
)

// Location is the time zone in which "daily", "weekly" and "monthly" are
// evaluated.
var Location = loadLocation()

func loadLocation() *time.Location {
	if loc, err := time.LoadLocation("Europe/Berlin"); err == nil {
		return loc
	}
	return time.UTC
}

func sameDay(a, b time.Time) bool {
	ay, am, ad := a.Date()
	by, bm, bd := b.Date()
	return ay == by && am == bm && ad == bd
}

// onDayDue reports whether a job scheduled for today (todayMatches) is due:
// it has not completed yet on today's date. Jobs only fire on their day; a
// day missed because the process was down is not caught up, so enabling a
// schedule never triggers an immediate out-of-schedule run.
func onDayDue(now, last time.Time, hasLast, todayMatches bool) bool {
	if !todayMatches {
		return false
	}
	return !hasLast || !sameDay(last.In(now.Location()), now)
}

// AnonymizeDue reports whether the daily auto-anonymization is due.
func AnonymizeDue(s *model.Settings, now, last time.Time, hasLast bool) bool {
	if !s.AutoAnonymizeEnabled || s.AnonymizeAfterMonths <= 0 {
		return false
	}
	return onDayDue(now, last, hasLast, true)
}

// RemindersDue reports whether the scheduled reminder mailing is due.
func RemindersDue(s *model.Settings, now, last time.Time, hasLast bool) bool {
	switch s.ReminderSchedule {
	case "weekly":
		// time.Weekday: Sunday = 0; settings: Monday = 1 .. Sunday = 7.
		wd := int(now.Weekday())
		if wd == 0 {
			wd = 7
		}
		return onDayDue(now, last, hasLast, wd == s.ReminderWeekday)
	case "monthly":
		return onDayDue(now, last, hasLast, now.Day() == s.ReminderMonthday)
	}
	return false
}

// StatementsDue reports whether the monthly statement mailing is due (on the
// 1st of each month).
func StatementsDue(s *model.Settings, now, last time.Time, hasLast bool) bool {
	if !s.StatementEmailEnabled {
		return false
	}
	return onDayDue(now, last, hasLast, now.Day() == 1)
}

// PreviousMonth returns the half-open interval [from, to) covering the
// calendar month before now's month, in now's location.
func PreviousMonth(now time.Time) (from, to time.Time) {
	to = time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, now.Location())
	from = to.AddDate(0, -1, 0)
	return from, to
}
