-- +goose Up

-- Backfill NULLs in columns that the Go models scan into non-pointer types,
-- then forbid NULLs and add sanity CHECKs. (Fixes users seeded without
-- given_name/family_name crashing the scan.)

UPDATE users SET full_name = '' WHERE full_name IS NULL;
UPDATE users SET given_name = '' WHERE given_name IS NULL;
UPDATE users SET family_name = '' WHERE family_name IS NULL;
UPDATE users SET is_barteamer = FALSE WHERE is_barteamer IS NULL;
UPDATE users SET is_admin = FALSE WHERE is_admin IS NULL;
UPDATE users SET is_active = TRUE WHERE is_active IS NULL;
UPDATE users SET spending_limit_disabled = FALSE WHERE spending_limit_disabled IS NULL;
UPDATE users SET created_at = NOW() WHERE created_at IS NULL;
UPDATE users SET updated_at = COALESCE(created_at, NOW()) WHERE updated_at IS NULL;

ALTER TABLE users
    ALTER COLUMN full_name SET DEFAULT '',
    ALTER COLUMN full_name SET NOT NULL,
    ALTER COLUMN given_name SET DEFAULT '',
    ALTER COLUMN given_name SET NOT NULL,
    ALTER COLUMN family_name SET DEFAULT '',
    ALTER COLUMN family_name SET NOT NULL,
    ALTER COLUMN is_barteamer SET NOT NULL,
    ALTER COLUMN is_admin SET NOT NULL,
    ALTER COLUMN is_active SET NOT NULL,
    ALTER COLUMN spending_limit_disabled SET NOT NULL,
    ALTER COLUMN created_at SET NOT NULL,
    ALTER COLUMN updated_at SET NOT NULL;

UPDATE categories SET sort_order = 0 WHERE sort_order IS NULL;
UPDATE categories SET created_at = NOW() WHERE created_at IS NULL;
ALTER TABLE categories
    ALTER COLUMN sort_order SET NOT NULL,
    ALTER COLUMN created_at SET NOT NULL;

UPDATE items SET sort_order = 0 WHERE sort_order IS NULL;
UPDATE items SET created_at = NOW() WHERE created_at IS NULL;
UPDATE items SET updated_at = COALESCE(created_at, NOW()) WHERE updated_at IS NULL;
ALTER TABLE items
    ALTER COLUMN sort_order SET NOT NULL,
    ALTER COLUMN created_at SET NOT NULL,
    ALTER COLUMN updated_at SET NOT NULL;

UPDATE transactions SET type = 'purchase' WHERE type IS NULL;
UPDATE transactions SET created_at = NOW() WHERE created_at IS NULL;
ALTER TABLE transactions
    ALTER COLUMN type SET NOT NULL,
    ALTER COLUMN created_at SET NOT NULL;

UPDATE settings SET
    warning_limit = COALESCE(warning_limit, 0),
    hard_spending_limit = COALESCE(hard_spending_limit, 0),
    hard_limit_enabled = COALESCE(hard_limit_enabled, FALSE),
    custom_tx_min = COALESCE(custom_tx_min, 0),
    custom_tx_max = COALESCE(custom_tx_max, 0),
    max_item_quantity = COALESCE(max_item_quantity, 10),
    cancellation_minutes = COALESCE(cancellation_minutes, 30),
    pagination_size = COALESCE(pagination_size, 20),
    smtp_host = COALESCE(smtp_host, ''),
    smtp_port = COALESCE(smtp_port, 587),
    smtp_user = COALESCE(smtp_user, ''),
    smtp_password = COALESCE(smtp_password, ''),
    smtp_from = COALESCE(smtp_from, ''),
    email_template = COALESCE(email_template, ''),
    updated_at = COALESCE(updated_at, NOW());
ALTER TABLE settings
    ALTER COLUMN warning_limit SET NOT NULL,
    ALTER COLUMN hard_spending_limit SET NOT NULL,
    ALTER COLUMN hard_limit_enabled SET NOT NULL,
    ALTER COLUMN custom_tx_min SET NOT NULL,
    ALTER COLUMN custom_tx_max SET NOT NULL,
    ALTER COLUMN max_item_quantity SET NOT NULL,
    ALTER COLUMN cancellation_minutes SET NOT NULL,
    ALTER COLUMN pagination_size SET NOT NULL,
    ALTER COLUMN smtp_host SET NOT NULL,
    ALTER COLUMN smtp_port SET NOT NULL,
    ALTER COLUMN smtp_user SET NOT NULL,
    ALTER COLUMN smtp_password SET NOT NULL,
    ALTER COLUMN smtp_from SET NOT NULL,
    ALTER COLUMN email_template SET NOT NULL,
    ALTER COLUMN updated_at SET NOT NULL;

-- CHECK constraints. Value-range checks on money are NOT VALID so that old
-- production rows can never make the migration fail; they are enforced for
-- every new or changed row.
ALTER TABLE transactions ADD CONSTRAINT transactions_type_check
    CHECK (type IN ('purchase', 'deposit', 'custom', 'cancellation'));
ALTER TABLE transactions ADD CONSTRAINT transactions_amount_range
    CHECK (abs(amount) <= 100000000) NOT VALID;
ALTER TABLE items ADD CONSTRAINT items_price_barteamer_range
    CHECK (price_barteamer > 0 AND price_barteamer <= 10000000) NOT VALID;
ALTER TABLE items ADD CONSTRAINT items_price_helfer_range
    CHECK (price_helfer > 0 AND price_helfer <= 10000000) NOT VALID;

-- Mirrors validation in internal/handler/admin/settings.go.
ALTER TABLE settings ADD CONSTRAINT settings_max_item_quantity_range
    CHECK (max_item_quantity BETWEEN 1 AND 100) NOT VALID;
ALTER TABLE settings ADD CONSTRAINT settings_cancellation_minutes_range
    CHECK (cancellation_minutes BETWEEN 0 AND 10080) NOT VALID;
ALTER TABLE settings ADD CONSTRAINT settings_pagination_size_range
    CHECK (pagination_size BETWEEN 1 AND 500) NOT VALID;
ALTER TABLE settings ADD CONSTRAINT settings_anonymize_after_months_range
    CHECK (anonymize_after_months BETWEEN 0 AND 120) NOT VALID;
ALTER TABLE settings ADD CONSTRAINT settings_smtp_port_range
    CHECK (smtp_port BETWEEN 1 AND 65535) NOT VALID;
ALTER TABLE settings ADD CONSTRAINT settings_money_range
    CHECK (abs(warning_limit) <= 100000000 AND abs(hard_spending_limit) <= 100000000
       AND abs(custom_tx_min) <= 100000000 AND abs(custom_tx_max) <= 100000000) NOT VALID;

CREATE INDEX idx_transactions_user_created ON transactions (user_id, created_at DESC, id DESC);
CREATE INDEX idx_transactions_cancels_id ON transactions (cancels_id) WHERE cancels_id IS NOT NULL;

-- +goose Down

DROP INDEX IF EXISTS idx_transactions_cancels_id;
DROP INDEX IF EXISTS idx_transactions_user_created;

ALTER TABLE settings DROP CONSTRAINT IF EXISTS settings_money_range;
ALTER TABLE settings DROP CONSTRAINT IF EXISTS settings_smtp_port_range;
ALTER TABLE settings DROP CONSTRAINT IF EXISTS settings_anonymize_after_months_range;
ALTER TABLE settings DROP CONSTRAINT IF EXISTS settings_pagination_size_range;
ALTER TABLE settings DROP CONSTRAINT IF EXISTS settings_cancellation_minutes_range;
ALTER TABLE settings DROP CONSTRAINT IF EXISTS settings_max_item_quantity_range;
ALTER TABLE items DROP CONSTRAINT IF EXISTS items_price_helfer_range;
ALTER TABLE items DROP CONSTRAINT IF EXISTS items_price_barteamer_range;
ALTER TABLE transactions DROP CONSTRAINT IF EXISTS transactions_amount_range;
ALTER TABLE transactions DROP CONSTRAINT IF EXISTS transactions_type_check;

ALTER TABLE settings
    ALTER COLUMN updated_at DROP NOT NULL,
    ALTER COLUMN email_template DROP NOT NULL,
    ALTER COLUMN smtp_from DROP NOT NULL,
    ALTER COLUMN smtp_password DROP NOT NULL,
    ALTER COLUMN smtp_user DROP NOT NULL,
    ALTER COLUMN smtp_port DROP NOT NULL,
    ALTER COLUMN smtp_host DROP NOT NULL,
    ALTER COLUMN pagination_size DROP NOT NULL,
    ALTER COLUMN cancellation_minutes DROP NOT NULL,
    ALTER COLUMN max_item_quantity DROP NOT NULL,
    ALTER COLUMN custom_tx_max DROP NOT NULL,
    ALTER COLUMN custom_tx_min DROP NOT NULL,
    ALTER COLUMN hard_limit_enabled DROP NOT NULL,
    ALTER COLUMN hard_spending_limit DROP NOT NULL,
    ALTER COLUMN warning_limit DROP NOT NULL;

ALTER TABLE transactions
    ALTER COLUMN created_at DROP NOT NULL,
    ALTER COLUMN type DROP NOT NULL;

ALTER TABLE items
    ALTER COLUMN updated_at DROP NOT NULL,
    ALTER COLUMN created_at DROP NOT NULL,
    ALTER COLUMN sort_order DROP NOT NULL;

ALTER TABLE categories
    ALTER COLUMN created_at DROP NOT NULL,
    ALTER COLUMN sort_order DROP NOT NULL;

ALTER TABLE users
    ALTER COLUMN updated_at DROP NOT NULL,
    ALTER COLUMN created_at DROP NOT NULL,
    ALTER COLUMN spending_limit_disabled DROP NOT NULL,
    ALTER COLUMN is_active DROP NOT NULL,
    ALTER COLUMN is_admin DROP NOT NULL,
    ALTER COLUMN is_barteamer DROP NOT NULL,
    ALTER COLUMN family_name DROP DEFAULT,
    ALTER COLUMN family_name DROP NOT NULL,
    ALTER COLUMN given_name DROP DEFAULT,
    ALTER COLUMN given_name DROP NOT NULL,
    ALTER COLUMN full_name DROP DEFAULT,
    ALTER COLUMN full_name DROP NOT NULL;
