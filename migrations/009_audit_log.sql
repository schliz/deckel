-- +goose Up
CREATE TABLE audit_events (
    id            BIGSERIAL PRIMARY KEY,
    created_at    TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    actor_user_id BIGINT REFERENCES users(id) ON DELETE SET NULL,
    actor_email   TEXT NOT NULL,
    action        TEXT NOT NULL,
    target_type   TEXT,
    target_id     BIGINT,
    details       JSONB NOT NULL DEFAULT '{}'
);
CREATE INDEX idx_audit_events_created_at ON audit_events (created_at DESC);

-- +goose Down
DROP TABLE audit_events;
