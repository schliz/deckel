package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/schliz/deckel/internal/model"
)

// ToggleFavorite flips the favourite state of an item for a user and returns
// the new state. Only items that are not soft-deleted can become favourites;
// removing a favourite always works. Returns ErrNotFound if the item does not
// exist (or is deleted) and is not currently a favourite.
func ToggleFavorite(ctx context.Context, db DBTX, userID, itemID int64) (bool, error) {
	tag, err := db.Exec(ctx, `DELETE FROM user_favorites WHERE user_id = $1 AND item_id = $2`, userID, itemID)
	if err != nil {
		return false, fmt.Errorf("toggle favorite: delete: %w", err)
	}
	if tag.RowsAffected() > 0 {
		return false, nil
	}
	tag, err = db.Exec(ctx, `
		INSERT INTO user_favorites (user_id, item_id)
		SELECT $1, id FROM items WHERE id = $2 AND deleted_at IS NULL
		ON CONFLICT DO NOTHING`, userID, itemID)
	if err != nil {
		return false, fmt.Errorf("toggle favorite: insert: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return false, ErrNotFound
	}
	return true, nil
}

// ListFavoriteItems returns the user's favourite items that are not
// soft-deleted, most recently starred first.
func ListFavoriteItems(ctx context.Context, db DBTX, userID int64) ([]model.Item, error) {
	rows, err := db.Query(ctx, `
		SELECT i.id, i.category_id, i.name, i.price_barteamer, i.price_helfer, i.sort_order, i.deleted_at, i.created_at, i.updated_at
		FROM user_favorites f
		JOIN items i ON i.id = f.item_id
		WHERE f.user_id = $1 AND i.deleted_at IS NULL
		ORDER BY f.created_at DESC, i.id`, userID)
	if err != nil {
		return nil, fmt.Errorf("list favorite items: %w", err)
	}
	defer rows.Close()
	return collectItems(rows)
}

// ListRecentItems returns up to limit distinct, non-deleted items the user
// bought (non-cancelled purchases on the user's tab) since the given time,
// most recent first. Transactions store the item title, not the item id, so
// items are matched by name.
func ListRecentItems(ctx context.Context, db DBTX, userID int64, since time.Time, limit int) ([]model.Item, error) {
	rows, err := db.Query(ctx, `
		SELECT i.id, i.category_id, i.name, i.price_barteamer, i.price_helfer, i.sort_order, i.deleted_at, i.created_at, i.updated_at
		FROM (
			SELECT item_title, MAX(created_at) AS last_at
			FROM transactions
			WHERE user_id = $1 AND type = 'purchase' AND cancelled_at IS NULL
			  AND item_title IS NOT NULL AND created_at >= $2
			GROUP BY item_title
		) t
		JOIN items i ON i.name = t.item_title AND i.deleted_at IS NULL
		ORDER BY t.last_at DESC, i.id
		LIMIT $3`, userID, since, limit)
	if err != nil {
		return nil, fmt.Errorf("list recent items: %w", err)
	}
	defer rows.Close()
	return collectItems(rows)
}

func collectItems(rows pgx.Rows) ([]model.Item, error) {
	var items []model.Item
	for rows.Next() {
		var it model.Item
		if err := scanItem(rows, &it); err != nil {
			return nil, fmt.Errorf("scan item: %w", err)
		}
		items = append(items, it)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate items: %w", err)
	}
	return items, nil
}

// BookingNotice is a transaction on a user's tab that someone else created.
type BookingNotice struct {
	model.Transaction
	// CreatorIsKiosk is true if the creator is a kiosk account; otherwise the
	// creator is an admin (or unknown if CreatorKnown is false).
	CreatorIsKiosk bool
	CreatorKnown   bool
}

// ListUnseenForeignBookings returns transactions on the user's tab created by
// someone else (kiosk/admin, including cancellations) since the user's
// bookings_seen_at, newest first.
func ListUnseenForeignBookings(ctx context.Context, db DBTX, userID int64, limit int) ([]BookingNotice, error) {
	rows, err := db.Query(ctx, `
		SELECT `+transactionColumnsT+`, COALESCE(c.is_kiosk, FALSE), c.id IS NOT NULL
		FROM transactions t
		JOIN users u ON u.id = t.user_id
		LEFT JOIN users c ON c.id = t.created_by_user_id
		WHERE t.user_id = $1
		  AND t.created_by_user_id IS NOT NULL AND t.created_by_user_id <> t.user_id
		  AND t.created_at > u.bookings_seen_at
		ORDER BY t.created_at DESC, t.id DESC
		LIMIT $2`, userID, limit)
	if err != nil {
		return nil, fmt.Errorf("list unseen bookings: %w", err)
	}
	defer rows.Close()
	var out []BookingNotice
	for rows.Next() {
		var n BookingNotice
		dest := transactionDest(&n.Transaction)
		dest = append(dest, &n.CreatorIsKiosk, &n.CreatorKnown)
		if err := rows.Scan(dest...); err != nil {
			return nil, fmt.Errorf("scan booking notice: %w", err)
		}
		out = append(out, n)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate booking notices: %w", err)
	}
	return out, nil
}

// MarkBookingsSeen sets the user's bookings_seen_at to now.
func MarkBookingsSeen(ctx context.Context, db DBTX, userID int64) error {
	tag, err := db.Exec(ctx, `UPDATE users SET bookings_seen_at = NOW() WHERE id = $1`, userID)
	if err != nil {
		return fmt.Errorf("mark bookings seen: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// StatementTotals sums a user's transactions of one period by type, in cents
// (signed as booked: debits negative).
type StatementTotals struct {
	Purchases     int64
	Custom        int64
	Deposits      int64
	Cancellations int64
	Net           int64
	Count         int
}

// GetStatementTotals sums the user's transactions with from <= created_at < to.
func GetStatementTotals(ctx context.Context, db DBTX, userID int64, from, to time.Time) (StatementTotals, error) {
	var s StatementTotals
	err := db.QueryRow(ctx, `
		SELECT COALESCE(SUM(amount) FILTER (WHERE type = 'purchase'), 0),
		       COALESCE(SUM(amount) FILTER (WHERE type = 'custom'), 0),
		       COALESCE(SUM(amount) FILTER (WHERE type = 'deposit'), 0),
		       COALESCE(SUM(amount) FILTER (WHERE type = 'cancellation'), 0),
		       COALESCE(SUM(amount), 0),
		       COUNT(*)
		FROM transactions
		WHERE user_id = $1 AND created_at >= $2 AND created_at < $3`, userID, from, to).Scan(
		&s.Purchases, &s.Custom, &s.Deposits, &s.Cancellations, &s.Net, &s.Count)
	if err != nil {
		return s, fmt.Errorf("get statement totals: %w", err)
	}
	return s, nil
}

// GetBalanceAsOf returns the user's balance just before the given instant:
// the current balance minus everything booked at or after it.
func GetBalanceAsOf(ctx context.Context, db DBTX, userID int64, at time.Time) (int64, error) {
	var balance int64
	err := db.QueryRow(ctx, `
		SELECT u.balance_carryover + u.tx_balance - COALESCE((
			SELECT SUM(t.amount) FROM transactions t
			WHERE t.user_id = u.id AND t.created_at >= $2), 0)
		FROM users u WHERE u.id = $1`, userID, at).Scan(&balance)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return 0, ErrNotFound
		}
		return 0, fmt.Errorf("get balance as of: %w", err)
	}
	return balance, nil
}

// ListTransactionsInRange returns the user's transactions with
// from <= created_at < to, oldest first.
func ListTransactionsInRange(ctx context.Context, db DBTX, userID int64, from, to time.Time) ([]model.Transaction, error) {
	rows, err := db.Query(ctx, `
		SELECT `+transactionColumns+`
		FROM transactions
		WHERE user_id = $1 AND created_at >= $2 AND created_at < $3
		ORDER BY created_at, id`, userID, from, to)
	if err != nil {
		return nil, fmt.Errorf("list transactions in range: %w", err)
	}
	defer rows.Close()
	return collectTransactions(rows)
}
