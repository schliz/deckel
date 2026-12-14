-- +goose Up
CREATE TABLE user_favorites (
    user_id    BIGINT NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    item_id    BIGINT NOT NULL REFERENCES items (id) ON DELETE CASCADE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (user_id, item_id)
);

-- Bookings on a member's tab made by someone else (kiosk/admin) after this
-- point are shown as a notice. Existing users start "seen now".
ALTER TABLE users ADD COLUMN bookings_seen_at TIMESTAMPTZ NOT NULL DEFAULT NOW();

-- Optional kiosk PIN: PBKDF2 hash only, with brute-force lockout state.
ALTER TABLE users ADD COLUMN kiosk_pin_hash TEXT NULL;
ALTER TABLE users ADD COLUMN kiosk_pin_failed_attempts INT NOT NULL DEFAULT 0;
ALTER TABLE users ADD COLUMN kiosk_pin_locked_until TIMESTAMPTZ NULL;

-- +goose Down
ALTER TABLE users DROP COLUMN kiosk_pin_locked_until;
ALTER TABLE users DROP COLUMN kiosk_pin_failed_attempts;
ALTER TABLE users DROP COLUMN kiosk_pin_hash;
ALTER TABLE users DROP COLUMN bookings_seen_at;
DROP TABLE user_favorites;
