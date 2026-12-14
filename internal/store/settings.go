package store

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/schliz/deckel/internal/model"
)

// settingsCacheTTL bounds how long a settings snapshot is served from memory.
const settingsCacheTTL = 5 * time.Second

// settingsCache is a process-local cache of the settings singleton. gen is
// bumped on every invalidation so that a read that started before an
// invalidation cannot repopulate the cache with stale data.
var settingsCache struct {
	mu      sync.Mutex
	value   model.Settings
	expires time.Time
	valid   bool
	gen     uint64
}

// InvalidateSettingsCache drops the cached settings snapshot.
func InvalidateSettingsCache() {
	settingsCache.mu.Lock()
	settingsCache.valid = false
	settingsCache.gen++
	settingsCache.mu.Unlock()
}

// GetSettings reads the singleton settings row (id=1). Reads through a
// connection pool are served from an in-process cache (TTL 5 s, invalidated
// by UpdateSettings) and return a private copy. Reads inside a transaction
// always hit the database so they observe that transaction's own writes.
// With several replicas, a change made on another instance becomes visible
// after at most the TTL.
func GetSettings(ctx context.Context, db DBTX) (*model.Settings, error) {
	if _, ok := db.(*pgxpool.Pool); !ok {
		return loadSettings(ctx, db)
	}

	settingsCache.mu.Lock()
	if settingsCache.valid && time.Now().Before(settingsCache.expires) {
		cp := settingsCache.value
		settingsCache.mu.Unlock()
		return &cp, nil
	}
	gen := settingsCache.gen
	settingsCache.mu.Unlock()

	s, err := loadSettings(ctx, db)
	if err != nil {
		return nil, err
	}

	settingsCache.mu.Lock()
	if settingsCache.gen == gen {
		settingsCache.value = *s
		settingsCache.expires = time.Now().Add(settingsCacheTTL)
		settingsCache.valid = true
	}
	settingsCache.mu.Unlock()

	cp := *s
	return &cp, nil
}

func loadSettings(ctx context.Context, db DBTX) (*model.Settings, error) {
	var s model.Settings
	err := db.QueryRow(ctx, `
		SELECT id, warning_limit, hard_spending_limit, hard_limit_enabled,
		       custom_tx_min, custom_tx_max, max_item_quantity,
		       cancellation_minutes, pagination_size,
		       smtp_host, smtp_port, smtp_user, smtp_password, smtp_from,
		       smtp_from_name, email_subject, email_template, updated_at,
		       anonymize_after_months,
		       auto_anonymize_enabled, reminder_schedule, reminder_weekday,
		       reminder_monthday, reminder_limit_type, statement_email_enabled,
		       kiosk_hide_balances, show_leaderboard, anonymize_descriptions
		FROM settings WHERE id = 1`).Scan(
		&s.ID, &s.WarningLimit, &s.HardSpendingLimit, &s.HardLimitEnabled,
		&s.CustomTxMin, &s.CustomTxMax, &s.MaxItemQuantity,
		&s.CancellationMinutes, &s.PaginationSize,
		&s.SMTPHost, &s.SMTPPort, &s.SMTPUser, &s.SMTPPassword, &s.SMTPFrom,
		&s.SMTPFromName, &s.EmailSubject, &s.EmailTemplate, &s.UpdatedAt,
		&s.AnonymizeAfterMonths,
		&s.AutoAnonymizeEnabled, &s.ReminderSchedule, &s.ReminderWeekday,
		&s.ReminderMonthday, &s.ReminderLimitType, &s.StatementEmailEnabled,
		&s.KioskHideBalances, &s.ShowLeaderboard, &s.AnonymizeDescriptions,
	)
	if err != nil {
		return nil, fmt.Errorf("get settings: %w", err)
	}
	return &s, nil
}

// UpdateSettings updates all fields of the singleton settings row and sets updated_at.
func UpdateSettings(ctx context.Context, db DBTX, s *model.Settings) error {
	_, err := db.Exec(ctx, `
		UPDATE settings SET
			warning_limit = $1,
			hard_spending_limit = $2,
			hard_limit_enabled = $3,
			custom_tx_min = $4,
			custom_tx_max = $5,
			max_item_quantity = $6,
			cancellation_minutes = $7,
			pagination_size = $8,
			smtp_host = $9,
			smtp_port = $10,
			smtp_user = $11,
			smtp_password = $12,
			smtp_from = $13,
			smtp_from_name = $14,
			email_subject = $15,
			email_template = $16,
			anonymize_after_months = $17,
			auto_anonymize_enabled = $18,
			reminder_schedule = $19,
			reminder_weekday = $20,
			reminder_monthday = $21,
			reminder_limit_type = $22,
			statement_email_enabled = $23,
			kiosk_hide_balances = $24,
			show_leaderboard = $25,
			anonymize_descriptions = $26,
			updated_at = NOW()
		WHERE id = 1`,
		s.WarningLimit, s.HardSpendingLimit, s.HardLimitEnabled,
		s.CustomTxMin, s.CustomTxMax, s.MaxItemQuantity,
		s.CancellationMinutes, s.PaginationSize,
		s.SMTPHost, s.SMTPPort, s.SMTPUser, s.SMTPPassword, s.SMTPFrom,
		s.SMTPFromName, s.EmailSubject, s.EmailTemplate,
		s.AnonymizeAfterMonths,
		s.AutoAnonymizeEnabled, s.ReminderSchedule, s.ReminderWeekday,
		s.ReminderMonthday, s.ReminderLimitType, s.StatementEmailEnabled,
		s.KioskHideBalances, s.ShowLeaderboard, s.AnonymizeDescriptions,
	)
	InvalidateSettingsCache()
	if err != nil {
		return fmt.Errorf("update settings: %w", err)
	}
	return nil
}
