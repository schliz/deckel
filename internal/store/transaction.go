package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/schliz/deckel/internal/model"
)

// ErrAnonymized indicates that the requested transaction has been anonymized
// (user_id is NULL) and can no longer be manipulated via user-identity-bound operations.
var ErrAnonymized = errors.New("transaction is anonymized")

// CreateTransaction inserts a new transaction and returns it with the generated ID and timestamp.
func CreateTransaction(ctx context.Context, db DBTX, t *model.Transaction) (*model.Transaction, error) {
	err := db.QueryRow(ctx, `
		INSERT INTO transactions (user_id, amount, item_title, unit_price, quantity, description, type, cancels_id, created_by_user_id)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
		RETURNING id, created_at`,
		t.UserID, t.Amount, t.ItemTitle, t.UnitPrice, t.Quantity, t.Description, t.Type, t.CancelsID, t.CreatedByUserID,
	).Scan(&t.ID, &t.CreatedAt)
	if err != nil {
		return nil, fmt.Errorf("create transaction: %w", err)
	}
	return t, nil
}

// GetTransaction returns the transaction with the given ID, or ErrNotFound if missing.
func GetTransaction(ctx context.Context, db DBTX, id int64) (*model.Transaction, error) {
	var t model.Transaction
	err := scanTransaction(db.QueryRow(ctx, `
		SELECT `+transactionColumns+`
		FROM transactions WHERE id = $1`, id), &t)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("get transaction: %w", err)
	}
	return &t, nil
}

// collectTransactions drains rows into a slice using scanTransaction.
func collectTransactions(rows pgx.Rows) ([]model.Transaction, error) {
	var txns []model.Transaction
	for rows.Next() {
		var t model.Transaction
		if err := scanTransaction(rows, &t); err != nil {
			return nil, fmt.Errorf("scan transaction: %w", err)
		}
		txns = append(txns, t)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate transactions: %w", err)
	}
	return txns, nil
}

// collectTransactionsWithUser drains rows into a slice using scanTransactionWithUser.
func collectTransactionsWithUser(rows pgx.Rows) ([]model.TransactionWithUser, error) {
	var txns []model.TransactionWithUser
	for rows.Next() {
		var t model.TransactionWithUser
		if err := scanTransactionWithUser(rows, &t); err != nil {
			return nil, fmt.Errorf("scan transaction with user: %w", err)
		}
		txns = append(txns, t)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate transactions with user: %w", err)
	}
	return txns, nil
}

// ListTransactionsByUser returns paginated transactions for a user (newest first) and the total count.
func ListTransactionsByUser(ctx context.Context, db DBTX, userID int64, limit, offset int) ([]model.Transaction, int, error) {
	var total int
	err := db.QueryRow(ctx, `
		SELECT COUNT(*) FROM transactions WHERE user_id = $1`, userID).Scan(&total)
	if err != nil {
		return nil, 0, fmt.Errorf("count transactions by user: %w", err)
	}

	rows, err := db.Query(ctx, `
		SELECT `+transactionColumns+`
		FROM transactions
		WHERE user_id = $1
		ORDER BY created_at DESC, id DESC
		LIMIT $2 OFFSET $3`, userID, limit, offset)
	if err != nil {
		return nil, 0, fmt.Errorf("list transactions by user: %w", err)
	}
	defer rows.Close()

	txns, err := collectTransactions(rows)
	if err != nil {
		return nil, 0, err
	}
	return txns, total, nil
}

// ListAllTransactionsByUser returns all transactions for a user (newest first), without pagination.
func ListAllTransactionsByUser(ctx context.Context, db DBTX, userID int64) ([]model.Transaction, error) {
	rows, err := db.Query(ctx, `
		SELECT `+transactionColumns+`
		FROM transactions
		WHERE user_id = $1
		ORDER BY created_at DESC, id DESC`, userID)
	if err != nil {
		return nil, fmt.Errorf("list all transactions by user: %w", err)
	}
	defer rows.Close()

	return collectTransactions(rows)
}

// ListAllTransactions returns paginated transactions across all users (newest first),
// joined with user info, and the total count.
func ListAllTransactions(ctx context.Context, db DBTX, limit, offset int) ([]model.TransactionWithUser, int, error) {
	var total int
	err := db.QueryRow(ctx, `SELECT COUNT(*) FROM transactions`).Scan(&total)
	if err != nil {
		return nil, 0, fmt.Errorf("count all transactions: %w", err)
	}

	rows, err := db.Query(ctx, `
		SELECT `+transactionColumnsT+`,
		       COALESCE(u.full_name, ''), COALESCE(u.email, '')
		FROM transactions t
		LEFT JOIN users u ON u.id = t.user_id
		ORDER BY t.created_at DESC, t.id DESC
		LIMIT $1 OFFSET $2`, limit, offset)
	if err != nil {
		return nil, 0, fmt.Errorf("list all transactions: %w", err)
	}
	defer rows.Close()

	txns, err := collectTransactionsWithUser(rows)
	if err != nil {
		return nil, 0, err
	}
	return txns, total, nil
}

// CountTransactionsByUser returns the total number of transactions for a given user.
func CountTransactionsByUser(ctx context.Context, db DBTX, userID int64) (int, error) {
	var count int
	err := db.QueryRow(ctx, `
		SELECT COUNT(*) FROM transactions WHERE user_id = $1`, userID).Scan(&count)
	if err != nil {
		return 0, fmt.Errorf("count transactions by user: %w", err)
	}
	return count, nil
}

// CancelTransaction locks and reads the original transaction (FOR UPDATE),
// then sets cancelled_at on it and inserts a counter-transaction with
// type=cancellation, amount=-original.amount and cancels_id pointing to the
// original. It returns ErrNotFound if the transaction is missing or already
// cancelled, and ErrAnonymized (before changing anything) if the original has
// been anonymized.
//
// If db is a connection pool rather than a transaction, the whole operation
// is run in its own transaction so the row lock and both writes are atomic.
func CancelTransaction(ctx context.Context, db DBTX, id, cancellerID int64) error {
	if pool, ok := db.(*pgxpool.Pool); ok {
		tx, err := pool.Begin(ctx)
		if err != nil {
			return fmt.Errorf("cancel transaction: begin: %w", err)
		}
		defer func() { _ = tx.Rollback(ctx) }()
		if err := cancelTransaction(ctx, tx, id, cancellerID); err != nil {
			return err
		}
		if err := tx.Commit(ctx); err != nil {
			return fmt.Errorf("cancel transaction: commit: %w", err)
		}
		return nil
	}
	return cancelTransaction(ctx, db, id, cancellerID)
}

func cancelTransaction(ctx context.Context, db DBTX, id, cancellerID int64) error {
	var userID *int64
	var amount int64
	var itemTitle, description *string
	var cancelledAt *time.Time
	err := db.QueryRow(ctx, `
		SELECT user_id, amount, item_title, description, cancelled_at
		FROM transactions WHERE id = $1 FOR UPDATE`, id).Scan(&userID, &amount, &itemTitle, &description, &cancelledAt)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		return fmt.Errorf("cancel transaction: get original: %w", err)
	}
	if cancelledAt != nil {
		return ErrNotFound
	}
	if userID == nil {
		return ErrAnonymized
	}

	if _, err := db.Exec(ctx, `UPDATE transactions SET cancelled_at = $2 WHERE id = $1`, id, time.Now()); err != nil {
		return fmt.Errorf("cancel transaction: update original: %w", err)
	}

	// Build storno description from original item title or description.
	stornoDesc := "Storno"
	if itemTitle != nil && *itemTitle != "" {
		stornoDesc = "Storno: " + *itemTitle
	} else if description != nil && *description != "" {
		stornoDesc = "Storno: " + *description
	}

	// Insert counter-transaction (no cancelled_at — it's the active reversal record).
	_, err = db.Exec(ctx, `
		INSERT INTO transactions (user_id, amount, description, type, cancels_id, created_by_user_id)
		VALUES ($1, $2, $3, 'cancellation', $4, $5)`,
		userID, -amount, stornoDesc, id, cancellerID)
	if err != nil {
		return fmt.Errorf("cancel transaction: insert counter: %w", err)
	}

	return nil
}

// ListTransactionsByCreator returns recent transactions created by a specific user
// (e.g., kiosk), joined with the target user's name and email.
func ListTransactionsByCreator(ctx context.Context, db DBTX, creatorID int64, limit int) ([]model.TransactionWithUser, error) {
	rows, err := db.Query(ctx, `
		SELECT `+transactionColumnsT+`,
		       COALESCE(u.full_name, ''), COALESCE(u.email, '')
		FROM transactions t
		LEFT JOIN users u ON u.id = t.user_id
		WHERE t.created_by_user_id = $1
		ORDER BY t.created_at DESC, t.id DESC
		LIMIT $2`, creatorID, limit)
	if err != nil {
		return nil, fmt.Errorf("list transactions by creator: %w", err)
	}
	defer rows.Close()

	return collectTransactionsWithUser(rows)
}
