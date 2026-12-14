-- +goose Up
ALTER TABLE settings
    ADD COLUMN auto_anonymize_enabled   BOOLEAN NOT NULL DEFAULT FALSE,
    ADD COLUMN reminder_schedule        TEXT    NOT NULL DEFAULT 'off',
    ADD COLUMN reminder_weekday         INTEGER NOT NULL DEFAULT 1,
    ADD COLUMN reminder_monthday        INTEGER NOT NULL DEFAULT 1,
    ADD COLUMN reminder_limit_type      TEXT    NOT NULL DEFAULT 'warning',
    ADD COLUMN statement_email_enabled  BOOLEAN NOT NULL DEFAULT FALSE,
    ADD COLUMN kiosk_hide_balances      BOOLEAN NOT NULL DEFAULT FALSE,
    ADD CONSTRAINT settings_reminder_schedule_check CHECK (reminder_schedule IN ('off', 'weekly', 'monthly')),
    ADD CONSTRAINT settings_reminder_weekday_check CHECK (reminder_weekday BETWEEN 1 AND 7),
    ADD CONSTRAINT settings_reminder_monthday_check CHECK (reminder_monthday BETWEEN 1 AND 28),
    ADD CONSTRAINT settings_reminder_limit_type_check CHECK (reminder_limit_type IN ('warning', 'hard'));

-- One row per background job: the scheduler runs a job at most once per period.
CREATE TABLE job_runs (
    name        TEXT PRIMARY KEY,
    last_run_at TIMESTAMPTZ NOT NULL
);

-- +goose Down
DROP TABLE job_runs;
ALTER TABLE settings
    DROP CONSTRAINT settings_reminder_limit_type_check,
    DROP CONSTRAINT settings_reminder_monthday_check,
    DROP CONSTRAINT settings_reminder_weekday_check,
    DROP CONSTRAINT settings_reminder_schedule_check,
    DROP COLUMN kiosk_hide_balances,
    DROP COLUMN statement_email_enabled,
    DROP COLUMN reminder_limit_type,
    DROP COLUMN reminder_monthday,
    DROP COLUMN reminder_weekday,
    DROP COLUMN reminder_schedule,
    DROP COLUMN auto_anonymize_enabled;
