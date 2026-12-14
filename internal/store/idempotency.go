package store

import (
	"context"
	"fmt"
)

// ClaimIdempotencyKey registers (userID, key) inside the booking transaction.
// If the key is new it returns claimed=true and the caller must book and then
// call SetIdempotencyTransaction. If the key was used before it returns
// claimed=false and the transaction ID of the original booking. A concurrent
// request with the same key blocks on the unique index until the first
// transaction commits or rolls back.
// Rows older than one day are removed on every insert.
func ClaimIdempotencyKey(ctx context.Context, db DBTX, userID int64, key string) (claimed bool, existingTxnID int64, err error) {
	if _, err := db.Exec(ctx, `DELETE FROM idempotency_keys WHERE created_at < NOW() - INTERVAL '1 day'`); err != nil {
		return false, 0, fmt.Errorf("cleanup idempotency keys: %w", err)
	}
	tag, err := db.Exec(ctx, `
		INSERT INTO idempotency_keys (user_id, key, transaction_id)
		VALUES ($1, $2, 0)
		ON CONFLICT (user_id, key) DO NOTHING`, userID, key)
	if err != nil {
		return false, 0, fmt.Errorf("claim idempotency key: %w", err)
	}
	if tag.RowsAffected() == 1 {
		return true, 0, nil
	}
	err = db.QueryRow(ctx, `SELECT transaction_id FROM idempotency_keys WHERE user_id = $1 AND key = $2`,
		userID, key).Scan(&existingTxnID)
	if err != nil {
		return false, 0, fmt.Errorf("read idempotency key: %w", err)
	}
	return false, existingTxnID, nil
}

// SetIdempotencyTransaction links a claimed key to the transaction it booked.
func SetIdempotencyTransaction(ctx context.Context, db DBTX, userID int64, key string, txnID int64) error {
	_, err := db.Exec(ctx, `UPDATE idempotency_keys SET transaction_id = $3 WHERE user_id = $1 AND key = $2`,
		userID, key, txnID)
	if err != nil {
		return fmt.Errorf("set idempotency transaction: %w", err)
	}
	return nil
}
