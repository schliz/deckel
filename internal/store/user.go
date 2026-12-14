package store

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/schliz/deckel/internal/model"
)

// ErrNotFound indicates that the requested record does not exist.
var ErrNotFound = errors.New("not found")

// GetUserByEmail returns the user with the given email, or nil + ErrNotFound if missing.
func GetUserByEmail(ctx context.Context, db DBTX, email string) (*model.User, error) {
	var u model.User
	err := scanUser(db.QueryRow(ctx, `SELECT `+userColumns+` FROM users WHERE email = $1`, email), &u)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("get user by email: %w", err)
	}
	return &u, nil
}

// CreateUser inserts a new user and returns it with the generated ID and
// timestamps. If a user with the same email is created concurrently (e.g.
// two simultaneous first logins), the INSERT is made idempotent via
// ON CONFLICT so callers get the existing row back instead of an error.
func CreateUser(ctx context.Context, db DBTX, u *model.User) (*model.User, error) {
	var out model.User
	err := scanUser(db.QueryRow(ctx, `
		INSERT INTO users (email, full_name, given_name, family_name, is_barteamer, is_admin, is_kiosk, is_active, spending_limit_disabled)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
		ON CONFLICT (email) DO UPDATE SET email = EXCLUDED.email
		RETURNING `+userColumns,
		u.Email, u.FullName, u.GivenName, u.FamilyName,
		u.IsBarteamer, u.IsAdmin, u.IsKiosk, u.IsActive, u.SpendingLimitDisabled,
	), &out)
	if err != nil {
		return nil, fmt.Errorf("create user: %w", err)
	}
	return &out, nil
}

// UpdateUserProfile updates a user's profile fields and updated_at timestamp.
func UpdateUserProfile(ctx context.Context, db DBTX, id int64, fullName, givenName, familyName string, isAdmin, isKiosk bool) error {
	_, err := db.Exec(ctx, `
		UPDATE users
		SET full_name = $2, given_name = $3, family_name = $4, is_admin = $5, is_kiosk = $6, updated_at = NOW()
		WHERE id = $1`,
		id, fullName, givenName, familyName, isAdmin, isKiosk,
	)
	if err != nil {
		return fmt.Errorf("update user profile: %w", err)
	}
	return nil
}

// GetUserBalanceForUpdate returns the user's balance (carryover + stored
// transaction balance) and takes a FOR UPDATE lock on the user row in the
// same statement. It must be called within a transaction to prevent
// concurrent balance modifications.
func GetUserBalanceForUpdate(ctx context.Context, db DBTX, userID int64) (int64, error) {
	var balance int64
	err := db.QueryRow(ctx, `
		SELECT balance_carryover + tx_balance FROM users WHERE id = $1 FOR UPDATE`, userID).Scan(&balance)
	if err != nil {
		return 0, fmt.Errorf("get user balance for update: %w", err)
	}
	return balance, nil
}

// GetUserBalance returns the balance of the given user (balance_carryover +
// the trigger-maintained tx_balance).
func GetUserBalance(ctx context.Context, db DBTX, userID int64) (int64, error) {
	var balance int64
	err := db.QueryRow(ctx, `
		SELECT balance_carryover + tx_balance FROM users WHERE id = $1`, userID).Scan(&balance)
	if err != nil {
		return 0, fmt.Errorf("get user balance: %w", err)
	}
	return balance, nil
}

// GetUserRank returns the user's rank (1 = highest balance) and total active user count.
func GetUserRank(ctx context.Context, db DBTX, userID int64) (rank int, total int, err error) {
	err = db.QueryRow(ctx, `
		SELECT COUNT(*) + 1 FROM users u
		WHERE u.is_active = TRUE AND u.is_kiosk = FALSE
		  AND u.balance_carryover + u.tx_balance > (
			SELECT u2.balance_carryover + u2.tx_balance FROM users u2 WHERE u2.id = $1
		)`, userID).Scan(&rank)
	if err != nil {
		return 0, 0, fmt.Errorf("get user rank: %w", err)
	}

	err = db.QueryRow(ctx, `
		SELECT COUNT(*) FROM users WHERE is_active = TRUE AND is_kiosk = FALSE`).Scan(&total)
	if err != nil {
		return 0, 0, fmt.Errorf("get total active users: %w", err)
	}

	return rank, total, nil
}

// GetAllBalancesSum returns the sum of all active users' balances.
func GetAllBalancesSum(ctx context.Context, db DBTX) (int64, error) {
	var sum int64
	err := db.QueryRow(ctx, `
		SELECT COALESCE(SUM(balance_carryover + tx_balance), 0)
		FROM users WHERE is_active = TRUE AND is_kiosk = FALSE`).Scan(&sum)
	if err != nil {
		return 0, fmt.Errorf("get all balances sum: %w", err)
	}
	return sum, nil
}

// GetNegativeBalancesSum returns the sum of balances for active users who have a negative balance.
func GetNegativeBalancesSum(ctx context.Context, db DBTX) (int64, error) {
	var sum int64
	err := db.QueryRow(ctx, `
		SELECT COALESCE(SUM(balance_carryover + tx_balance), 0)
		FROM users
		WHERE is_active = TRUE AND is_kiosk = FALSE AND balance_carryover + tx_balance < 0`).Scan(&sum)
	if err != nil {
		return 0, fmt.Errorf("get negative balances sum: %w", err)
	}
	return sum, nil
}

// collectUsersWithBalance drains rows of userColumnsU + balance.
func collectUsersWithBalance(rows pgx.Rows) ([]model.UserWithBalance, error) {
	var users []model.UserWithBalance
	for rows.Next() {
		var ub model.UserWithBalance
		if err := scanUserWithBalance(rows, &ub, false); err != nil {
			return nil, fmt.Errorf("scan user with balance: %w", err)
		}
		users = append(users, ub)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate users with balance: %w", err)
	}
	return users, nil
}

// ListUsersWithBalance returns a paginated list of users with their balance,
// sorted by balance ascending. It also returns the total count of users.
func ListUsersWithBalance(ctx context.Context, db DBTX, limit, offset int) ([]model.UserWithBalance, int, error) {
	var total int
	err := db.QueryRow(ctx, `SELECT COUNT(*) FROM users`).Scan(&total)
	if err != nil {
		return nil, 0, fmt.Errorf("count users: %w", err)
	}

	rows, err := db.Query(ctx, `
		SELECT `+userColumnsU+`, `+userBalanceExpr+` AS balance
		FROM users u
		ORDER BY balance ASC, u.id ASC
		LIMIT $1 OFFSET $2`, limit, offset)
	if err != nil {
		return nil, 0, fmt.Errorf("list users with balance: %w", err)
	}
	defer rows.Close()

	users, err := collectUsersWithBalance(rows)
	if err != nil {
		return nil, 0, err
	}
	return users, total, nil
}

// ListActiveUsersWithBalance returns all active, non-kiosk users with their balance.
func ListActiveUsersWithBalance(ctx context.Context, db DBTX) ([]model.UserWithBalance, error) {
	rows, err := db.Query(ctx, `
		SELECT `+userColumnsU+`, `+userBalanceExpr+` AS balance
		FROM users u
		WHERE u.is_active = TRUE AND u.is_kiosk = FALSE
		ORDER BY u.full_name ASC, u.id ASC`)
	if err != nil {
		return nil, fmt.Errorf("list active users with balance: %w", err)
	}
	defer rows.Close()

	return collectUsersWithBalance(rows)
}

// ToggleBarteamer flips the is_barteamer flag for the given user.
func ToggleBarteamer(ctx context.Context, db DBTX, id int64) error {
	ct, err := db.Exec(ctx,
		`UPDATE users SET is_barteamer = NOT is_barteamer, updated_at = NOW() WHERE id = $1`,
		id,
	)
	if err != nil {
		return fmt.Errorf("toggle barteamer: %w", err)
	}
	if ct.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// ToggleActive flips the is_active flag for the given user.
func ToggleActive(ctx context.Context, db DBTX, id int64) error {
	ct, err := db.Exec(ctx,
		`UPDATE users SET is_active = NOT is_active, updated_at = NOW() WHERE id = $1`,
		id,
	)
	if err != nil {
		return fmt.Errorf("toggle active: %w", err)
	}
	if ct.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// ToggleSpendingLimit flips the spending_limit_disabled flag for the given user.
func ToggleSpendingLimit(ctx context.Context, db DBTX, id int64) error {
	ct, err := db.Exec(ctx,
		`UPDATE users SET spending_limit_disabled = NOT spending_limit_disabled, updated_at = NOW() WHERE id = $1`,
		id,
	)
	if err != nil {
		return fmt.Errorf("toggle spending limit: %w", err)
	}
	if ct.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// CountUserReferences returns how many transactions still reference the
// given user, split by role: as the transacting party (user_id) and as the
// creator of the transaction (created_by_user_id, e.g. an admin deposit or
// a kiosk order entered on their behalf).
func CountUserReferences(ctx context.Context, db DBTX, id int64) (asUser, asCreator int, err error) {
	err = db.QueryRow(ctx, `
		SELECT
			COUNT(*) FILTER (WHERE user_id = $1),
			COUNT(*) FILTER (WHERE created_by_user_id = $1)
		FROM transactions
		WHERE user_id = $1 OR created_by_user_id = $1`, id).Scan(&asUser, &asCreator)
	if err != nil {
		return 0, 0, fmt.Errorf("count user references: %w", err)
	}
	return asUser, asCreator, nil
}

// DeleteUser hard-deletes a user row. Callers are responsible for verifying
// beforehand that the user is safe to delete (inactive, zero balance, no
// remaining transaction references); FK constraints act as a DB-level
// backstop.
func DeleteUser(ctx context.Context, db DBTX, id int64) error {
	ct, err := db.Exec(ctx, `DELETE FROM users WHERE id = $1`, id)
	if err != nil {
		return fmt.Errorf("delete user: %w", err)
	}
	if ct.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// GetUserWithBalance returns a single user with their balance and carryover.
func GetUserWithBalance(ctx context.Context, db DBTX, id int64) (*model.UserWithBalance, error) {
	var ub model.UserWithBalance
	err := scanUserWithBalance(db.QueryRow(ctx, `
		SELECT `+userColumnsU+`, `+userBalanceExpr+` AS balance, u.balance_carryover
		FROM users u
		WHERE u.id = $1`, id), &ub, true)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("get user with balance: %w", err)
	}
	return &ub, nil
}

// GetUserBalanceCarryover returns the accumulated carryover from anonymized transactions.
func GetUserBalanceCarryover(ctx context.Context, db DBTX, userID int64) (int64, error) {
	var carryover int64
	err := db.QueryRow(ctx, `SELECT balance_carryover FROM users WHERE id = $1`, userID).Scan(&carryover)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return 0, ErrNotFound
		}
		return 0, fmt.Errorf("get user balance carryover: %w", err)
	}
	return carryover, nil
}
