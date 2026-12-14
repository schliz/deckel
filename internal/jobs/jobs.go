// Package jobs runs the periodic background jobs (auto-anonymization,
// scheduled reminders, monthly statements). A ticker-driven Scheduler checks
// every job; a job runs at most once per period, guarded by a row in job_runs
// and a Postgres advisory lock so that several replicas never run it twice.
package jobs

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/schliz/deckel/internal/model"
	"github.com/schliz/deckel/internal/money"
	"github.com/schliz/deckel/internal/service/anonymize"
	"github.com/schliz/deckel/internal/service/reminders"
	"github.com/schliz/deckel/internal/store"
)

// SystemActor is the actor email recorded for events caused by jobs.
const SystemActor = "system"

// Job is one scheduled task.
type Job struct {
	Name string
	// Due decides from the settings and the last completed run whether the job
	// should run now.
	Due func(s *model.Settings, now, last time.Time, hasLast bool) bool
	// Run executes the job. A returned error leaves the job due (retried at the
	// next tick); nil marks the period as done.
	Run func(ctx context.Context, st *store.Store, s *model.Settings, now time.Time) error
}

// Scheduler runs due jobs periodically.
type Scheduler struct {
	Store        *store.Store
	Interval     time.Duration    // default 15 minutes
	InitialDelay time.Duration    // default 30 seconds
	Now          func() time.Time // default time.Now in Location
	Jobs         []Job
}

// New returns a Scheduler with the standard jobs. organization is used in
// statement mails.
func New(st *store.Store, organization string) *Scheduler {
	return &Scheduler{
		Store: st,
		Jobs: []Job{
			{Name: JobAnonymize, Due: AnonymizeDue, Run: runAnonymize},
			{Name: JobReminders, Due: RemindersDue, Run: runReminders},
			{Name: JobStatements, Due: StatementsDue, Run: func(ctx context.Context, st *store.Store, s *model.Settings, now time.Time) error {
				return runStatements(ctx, st, s, now, organization)
			}},
		},
	}
}

func (s *Scheduler) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now().In(Location)
}

// Run blocks until ctx is cancelled: first run after InitialDelay, then every
// Interval. It returns only after a job that is currently running has
// finished (jobs observe ctx).
func (s *Scheduler) Run(ctx context.Context) {
	interval := s.Interval
	if interval <= 0 {
		interval = 15 * time.Minute
	}
	delay := s.InitialDelay
	if delay <= 0 {
		delay = 30 * time.Second
	}
	timer := time.NewTimer(delay)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		}
		s.RunOnce(ctx)
		timer.Reset(interval)
	}
}

// RunOnce checks every job once and runs those that are due.
func (s *Scheduler) RunOnce(ctx context.Context) {
	for _, job := range s.Jobs {
		if ctx.Err() != nil {
			return
		}
		if err := s.runJob(ctx, job); err != nil && !errors.Is(err, context.Canceled) {
			slog.Error("job failed", "job", job.Name, "error", err)
		}
	}
}

func (s *Scheduler) runJob(ctx context.Context, job Job) error {
	db := s.Store.DB()
	settings, err := store.GetSettings(ctx, db)
	if err != nil {
		return err
	}
	last, hasLast, err := store.GetJobLastRun(ctx, db, job.Name)
	if err != nil {
		return err
	}
	if !job.Due(settings, s.now(), last, hasLast) {
		return nil
	}

	release, ok, err := s.Store.TryJobLock(ctx, job.Name)
	if err != nil {
		return err
	}
	if !ok {
		slog.Debug("job locked by another instance", "job", job.Name)
		return nil
	}
	defer release()

	// Another replica may have finished the job between our check and the lock.
	// Re-read the run state under the lock.
	last, hasLast, err = store.GetJobLastRun(ctx, db, job.Name)
	if err != nil {
		return err
	}
	if !job.Due(settings, s.now(), last, hasLast) {
		return nil
	}

	slog.Info("job starting", "job", job.Name)
	started := s.now()
	if err := job.Run(ctx, s.Store, settings, started); err != nil {
		return fmt.Errorf("%s: %w", job.Name, err)
	}
	if err := store.SetJobLastRun(ctx, db, job.Name, started); err != nil {
		return err
	}
	slog.Info("job finished", "job", job.Name)
	return nil
}

func systemAudit(ctx context.Context, db store.DBTX, action string, details map[string]any) error {
	return store.InsertAuditEvent(ctx, db, store.AuditEvent{
		ActorEmail: SystemActor,
		Action:     action,
		Details:    details,
	})
}

func runAnonymize(ctx context.Context, st *store.Store, s *model.Settings, _ time.Time) error {
	_, err := anonymize.RunWithHook(ctx, st, s.AnonymizeAfterMonths, SystemActor, s.AnonymizeDescriptions,
		func(ctx context.Context, tx pgx.Tx, res *anonymize.Result) error {
			return systemAudit(ctx, tx, "anonymization.run", map[string]any{
				"transactions":       res.TransactionCount,
				"users":              res.UserCount,
				"cutoff":             res.Cutoff.Format("2006-01-02"),
				"months":             s.AnonymizeAfterMonths,
				"scrub_descriptions": res.ScrubbedDescriptions,
				"trigger":            "auto",
			})
		})
	if errors.Is(err, anonymize.ErrDisabled) {
		return nil
	}
	return err
}

func runReminders(ctx context.Context, st *store.Store, s *model.Settings, _ time.Time) error {
	db := st.DB()
	if s.SMTPHost == "" {
		slog.Warn("scheduled reminders skipped: SMTP host not configured")
		return nil
	}
	if _, err := reminders.ParseTemplate(s.EmailTemplate); err != nil {
		slog.Warn("scheduled reminders skipped: invalid email template", "error", err)
		return nil
	}
	rcpts, err := reminders.Recipients(ctx, db, s, s.ReminderLimitType)
	if err != nil {
		return err
	}
	if len(rcpts) == 0 {
		return nil
	}
	sent, failed, sendErr := reminders.SendTo(ctx, reminders.NewMailer(s), s, rcpts)
	details := map[string]any{"type": s.ReminderLimitType, "sent": sent, "failed": failed, "trigger": "schedule"}
	if sendErr != nil {
		details["error"] = sendErr.Error()
	}
	actx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	if err := systemAudit(actx, db, "job.reminders", details); err != nil {
		slog.Error("job reminders: audit", "error", err)
	}
	return sendErr
}

var monthNames = [...]string{"Januar", "Februar", "März", "April", "Mai", "Juni", "Juli",
	"August", "September", "Oktober", "November", "Dezember"}

// MonthLabel returns e.g. "Mai 2026".
func MonthLabel(t time.Time) string {
	return fmt.Sprintf("%s %d", monthNames[t.Month()-1], t.Year())
}

// StatementBody renders the plain-text statement mail for one user.
func StatementBody(l store.StatementLine, period time.Time, organization string) string {
	var b strings.Builder
	name := l.User.GivenName
	if name == "" {
		name = l.User.FullName
	}
	fmt.Fprintf(&b, "Hallo %s,\n\n", name)
	fmt.Fprintf(&b, "dein Kontoauszug für %s", MonthLabel(period))
	if organization != "" {
		fmt.Fprintf(&b, " (%s)", organization)
	}
	b.WriteString(":\n\n")
	fmt.Fprintf(&b, "Buchungen:       %d\n", l.Count)
	fmt.Fprintf(&b, "Käufe:           %s\n", money.Format(l.Purchases))
	fmt.Fprintf(&b, "Einzahlungen:    %s\n", money.Format(l.Deposits))
	if l.Other != 0 {
		fmt.Fprintf(&b, "Sonstiges:       %s\n", money.Format(l.Other))
	}
	fmt.Fprintf(&b, "Endsaldo:        %s\n", money.Format(l.ClosingCents))
	return b.String()
}

func runStatements(ctx context.Context, st *store.Store, s *model.Settings, now time.Time, organization string) error {
	db := st.DB()
	if s.SMTPHost == "" {
		slog.Warn("monthly statements skipped: SMTP host not configured")
		return nil
	}
	// The period is the month before the occurrence, not before "now".
	from, to := PreviousMonth(StatementOccurrence(now))
	lines, err := store.MonthlyStatements(ctx, db, from, to)
	if err != nil {
		return err
	}
	mailer := reminders.NewMailer(s)
	subject := "Kontoauszug " + MonthLabel(from)
	sent, failed := 0, 0
	var abort error
	for _, l := range lines {
		if abort = ctx.Err(); abort != nil {
			break
		}
		if err := mailer.Send(l.User.Email, subject, StatementBody(l, from, organization)); err != nil {
			slog.Error("job statements: send", "user_id", l.User.ID, "error", err)
			failed++
			continue
		}
		sent++
	}
	details := map[string]any{"period": from.Format("2006-01"), "sent": sent, "failed": failed}
	if abort != nil {
		details["error"] = abort.Error()
	}
	actx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	if err := systemAudit(actx, db, "job.statements", details); err != nil {
		slog.Error("job statements: audit", "error", err)
	}
	if abort == nil && sent == 0 && failed > 0 {
		// Nothing went out (e.g. SMTP down): nobody got a mail, so a retry at
		// the next tick cannot double-send.
		return fmt.Errorf("all %d statement mails failed", failed)
	}
	return abort
}
