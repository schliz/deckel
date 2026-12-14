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

func startOfDay(t time.Time) time.Time {
	y, m, d := t.Date()
	return time.Date(y, m, d, 0, 0, 0, 0, t.Location())
}

// catchUpDue is the shared due rule. occ is the start (00:00 local) of the
// most recent scheduled occurrence <= now that is still eligible (ok=false:
// there is none, e.g. the schedule is off or the occurrence's period is over).
//
//   - A job that completed before occ is due: this runs it on the day and
//     catches up an occurrence missed because the process was down.
//   - A job that never ran (no last run) is due only if occ is today, so
//     enabling a schedule never fires retroactively; it starts with the next
//     occurrence.
//   - A job that completed at or after occ already ran for this period.
func catchUpDue(now, last time.Time, hasLast bool, occ time.Time, ok bool) bool {
	if !ok {
		return false
	}
	if !hasLast {
		return occ.Equal(startOfDay(now))
	}
	return last.Before(occ)
}

// DailyOccurrence is today's date: the daily job's most recent occurrence.
func DailyOccurrence(now time.Time) (time.Time, bool) {
	return startOfDay(now), true
}

// WeeklyOccurrence returns the most recent date <= now falling on weekday
// (Monday = 1 .. Sunday = 7, as in the settings). It lies 0..6 days back, so
// a missed occurrence is caught up for at most the following 6 days.
func WeeklyOccurrence(now time.Time, weekday int) (time.Time, bool) {
	if weekday < 1 || weekday > 7 {
		return time.Time{}, false
	}
	// time.Weekday: Sunday = 0.
	wd := int(now.Weekday())
	if wd == 0 {
		wd = 7
	}
	back := (wd - weekday + 7) % 7
	y, m, d := now.Date()
	return time.Date(y, m, d-back, 0, 0, 0, 0, now.Location()), true
}

// MonthlyOccurrence returns the monthday (1-28) of now's month if it has
// been reached. Before it, the last occurrence belongs to the previous month
// and is not caught up (ok=false): a missed monthly occurrence is only run
// late within its own month.
func MonthlyOccurrence(now time.Time, monthday int) (time.Time, bool) {
	if monthday < 1 || monthday > 28 || now.Day() < monthday {
		return time.Time{}, false
	}
	return time.Date(now.Year(), now.Month(), monthday, 0, 0, 0, 0, now.Location()), true
}

// StatementOccurrence returns the 1st of now's month, 00:00.
func StatementOccurrence(now time.Time) time.Time {
	return time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, now.Location())
}

// AnonymizeDue reports whether the daily auto-anonymization is due: once per
// calendar day; a missed day needs no catch-up since the next day covers it.
func AnonymizeDue(s *model.Settings, now, last time.Time, hasLast bool) bool {
	if !s.AutoAnonymizeEnabled || s.AnonymizeAfterMonths <= 0 {
		return false
	}
	occ, ok := DailyOccurrence(now)
	return catchUpDue(now, last, hasLast, occ, ok)
}

// RemindersDue reports whether the scheduled reminder mailing is due. Weekly:
// once per week on the configured weekday, caught up until the next one.
// Monthly: once per month from the configured monthday on, caught up until
// the end of that month.
func RemindersDue(s *model.Settings, now, last time.Time, hasLast bool) bool {
	var (
		occ time.Time
		ok  bool
	)
	switch s.ReminderSchedule {
	case "weekly":
		occ, ok = WeeklyOccurrence(now, s.ReminderWeekday)
	case "monthly":
		occ, ok = MonthlyOccurrence(now, s.ReminderMonthday)
	default:
		return false
	}
	return catchUpDue(now, last, hasLast, occ, ok)
}

// StatementsDue reports whether the monthly statement mailing is due: once
// per month, from the 1st on, caught up until the end of the month.
func StatementsDue(s *model.Settings, now, last time.Time, hasLast bool) bool {
	if !s.StatementEmailEnabled {
		return false
	}
	return catchUpDue(now, last, hasLast, StatementOccurrence(now), true)
}

// PreviousMonth returns the half-open interval [from, to) covering the
// calendar month before now's month, in now's location.
func PreviousMonth(now time.Time) (from, to time.Time) {
	to = time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, now.Location())
	from = to.AddDate(0, -1, 0)
	return from, to
}
