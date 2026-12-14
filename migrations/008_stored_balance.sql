-- +goose Up

-- users.tx_balance = SUM(amount) over the user's (non-anonymized)
-- transactions, maintained by a trigger. The full balance is
-- balance_carryover + tx_balance. Anonymization moves S from tx_balance to
-- balance_carryover (user_id becomes NULL, so the trigger subtracts S while
-- the run adds S to the carryover), keeping the sum constant.
ALTER TABLE users ADD COLUMN tx_balance BIGINT NOT NULL DEFAULT 0;

UPDATE users u SET tx_balance = s.total
FROM (SELECT user_id, SUM(amount) AS total FROM transactions
      WHERE user_id IS NOT NULL GROUP BY user_id) s
WHERE u.id = s.user_id;

-- +goose StatementBegin
CREATE FUNCTION transactions_sync_tx_balance() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
    IF TG_OP IN ('UPDATE', 'DELETE') AND OLD.user_id IS NOT NULL THEN
        UPDATE users SET tx_balance = tx_balance - OLD.amount WHERE id = OLD.user_id;
    END IF;
    IF TG_OP IN ('INSERT', 'UPDATE') AND NEW.user_id IS NOT NULL THEN
        UPDATE users SET tx_balance = tx_balance + NEW.amount WHERE id = NEW.user_id;
    END IF;
    RETURN NULL;
END;
$$;
-- +goose StatementEnd

CREATE TRIGGER transactions_sync_tx_balance_ins_del
    AFTER INSERT OR DELETE ON transactions
    FOR EACH ROW EXECUTE FUNCTION transactions_sync_tx_balance();

CREATE TRIGGER transactions_sync_tx_balance_upd
    AFTER UPDATE OF amount, user_id ON transactions
    FOR EACH ROW EXECUTE FUNCTION transactions_sync_tx_balance();

-- +goose Down

DROP TRIGGER IF EXISTS transactions_sync_tx_balance_upd ON transactions;
DROP TRIGGER IF EXISTS transactions_sync_tx_balance_ins_del ON transactions;
DROP FUNCTION IF EXISTS transactions_sync_tx_balance();
ALTER TABLE users DROP COLUMN IF EXISTS tx_balance;
