package store

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/schliz/deckel/internal/model"
)

// LockUser takes a FOR UPDATE lock on the user row and returns the user.
// It must run inside a transaction. Returns ErrNotFound if the user is gone.
func LockUser(ctx context.Context, db DBTX, id int64) (*model.User, error) {
	var u model.User
	err := db.QueryRow(ctx, `
		SELECT id, email, full_name, given_name, family_name,
		       is_barteamer, is_admin, is_kiosk, is_active, spending_limit_disabled,
		       created_at, updated_at
		FROM users WHERE id = $1 FOR UPDATE`, id).Scan(
		&u.ID, &u.Email, &u.FullName, &u.GivenName, &u.FamilyName,
		&u.IsBarteamer, &u.IsAdmin, &u.IsKiosk, &u.IsActive, &u.SpendingLimitDisabled,
		&u.CreatedAt, &u.UpdatedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("lock user: %w", err)
	}
	return &u, nil
}

// GetTransactionForUpdate returns the transaction with a FOR UPDATE row lock,
// or ErrNotFound. It must run inside a transaction.
func GetTransactionForUpdate(ctx context.Context, db DBTX, id int64) (*model.Transaction, error) {
	var t model.Transaction
	err := db.QueryRow(ctx, `
		SELECT id, user_id, amount, item_title, unit_price, quantity, description,
		       type, cancelled_at, cancels_id, created_by_user_id, created_at, anonymized_at
		FROM transactions WHERE id = $1 FOR UPDATE`, id).Scan(
		&t.ID, &t.UserID, &t.Amount, &t.ItemTitle, &t.UnitPrice, &t.Quantity, &t.Description,
		&t.Type, &t.CancelledAt, &t.CancelsID, &t.CreatedByUserID, &t.CreatedAt, &t.AnonymizedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("get transaction for update: %w", err)
	}
	return &t, nil
}
