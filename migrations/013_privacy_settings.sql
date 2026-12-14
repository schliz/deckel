-- +goose Up
-- Admin privacy switches. Defaults keep the previous behaviour.
ALTER TABLE settings ADD COLUMN show_leaderboard BOOLEAN NOT NULL DEFAULT TRUE;
ALTER TABLE settings ADD COLUMN anonymize_descriptions BOOLEAN NOT NULL DEFAULT FALSE;

-- +goose Down
ALTER TABLE settings DROP COLUMN anonymize_descriptions;
ALTER TABLE settings DROP COLUMN show_leaderboard;
