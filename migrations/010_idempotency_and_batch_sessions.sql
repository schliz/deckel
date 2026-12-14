-- +goose Up
CREATE TABLE idempotency_keys (
    user_id        BIGINT NOT NULL,
    key            UUID NOT NULL,
    transaction_id BIGINT NOT NULL,
    created_at     TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (user_id, key)
);
CREATE INDEX idx_idempotency_keys_created_at ON idempotency_keys (created_at);

CREATE TABLE menu_batch_sessions (
    token      TEXT PRIMARY KEY,
    created_by BIGINT NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    payload    JSONB NOT NULL
);

-- +goose Down
DROP TABLE menu_batch_sessions;
DROP TABLE idempotency_keys;
