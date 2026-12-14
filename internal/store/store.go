package store

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/schliz/deckel/internal/model"
)

// DBTX is the common interface satisfied by both *pgxpool.Pool and pgx.Tx,
// allowing store methods to run inside or outside a transaction.
type DBTX interface {
	Exec(ctx context.Context, sql string, arguments ...any) (pgconn.CommandTag, error)
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// Store provides data access methods backed by a PostgreSQL connection pool.
type Store struct {
	pool *pgxpool.Pool
}

// New creates a new Store with the given connection pool.
func New(pool *pgxpool.Pool) *Store {
	return &Store{pool: pool}
}

// DB returns the connection pool as a DBTX, for use in non-transactional queries.
func (s *Store) DB() DBTX {
	return s.pool
}

// WithTx begins a transaction, calls fn with it, and commits on success.
// If fn returns an error or panics, the transaction is rolled back.
func (s *Store) WithTx(ctx context.Context, fn func(pgx.Tx) error) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin transaction: %w", err)
	}

	defer func() {
		if p := recover(); p != nil {
			_ = tx.Rollback(ctx)
			panic(p)
		}
	}()

	if err := fn(tx); err != nil {
		if rbErr := tx.Rollback(ctx); rbErr != nil {
			return fmt.Errorf("rollback failed: %w (original error: %v)", rbErr, err)
		}
		return err
	}

	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit transaction: %w", err)
	}

	return nil
}

// scanner is satisfied by both pgx.Row and pgx.Rows.
type scanner interface {
	Scan(dest ...any) error
}

// userColumns is the shared column list for scanUser; prefix it with "u."
// via userColumnsAs when the query aliases the users table.
const userColumns = `id, email, full_name, given_name, family_name,
		       is_barteamer, is_admin, is_kiosk, is_active, spending_limit_disabled,
		       created_at, updated_at`

// userColumnsU is userColumns qualified with the alias "u".
const userColumnsU = `u.id, u.email, u.full_name, u.given_name, u.family_name,
		       u.is_barteamer, u.is_admin, u.is_kiosk, u.is_active, u.spending_limit_disabled,
		       u.created_at, u.updated_at`

// userBalanceExpr is the full balance of the user aliased as "u".
const userBalanceExpr = `(u.balance_carryover + u.tx_balance)`

func scanUser(row scanner, u *model.User) error {
	return row.Scan(
		&u.ID, &u.Email, &u.FullName, &u.GivenName, &u.FamilyName,
		&u.IsBarteamer, &u.IsAdmin, &u.IsKiosk, &u.IsActive, &u.SpendingLimitDisabled,
		&u.CreatedAt, &u.UpdatedAt,
	)
}

// scanUserWithBalance scans userColumnsU followed by the balance column, and
// additionally the carryover when withCarryover is true.
func scanUserWithBalance(row scanner, ub *model.UserWithBalance, withCarryover bool) error {
	dest := []any{
		&ub.ID, &ub.Email, &ub.FullName, &ub.GivenName, &ub.FamilyName,
		&ub.IsBarteamer, &ub.IsAdmin, &ub.IsKiosk, &ub.IsActive, &ub.SpendingLimitDisabled,
		&ub.CreatedAt, &ub.UpdatedAt,
		&ub.Balance,
	}
	if withCarryover {
		dest = append(dest, &ub.BalanceCarryover)
	}
	return row.Scan(dest...)
}

// transactionColumns is the shared column list for scanTransaction.
const transactionColumns = `id, user_id, amount, item_title, unit_price, quantity, description,
		       type, cancelled_at, cancels_id, created_by_user_id, created_at, anonymized_at`

// transactionColumnsT is transactionColumns qualified with the alias "t".
const transactionColumnsT = `t.id, t.user_id, t.amount, t.item_title, t.unit_price, t.quantity, t.description,
		       t.type, t.cancelled_at, t.cancels_id, t.created_by_user_id, t.created_at, t.anonymized_at`

func transactionDest(t *model.Transaction) []any {
	return []any{
		&t.ID, &t.UserID, &t.Amount, &t.ItemTitle, &t.UnitPrice, &t.Quantity, &t.Description,
		&t.Type, &t.CancelledAt, &t.CancelsID, &t.CreatedByUserID, &t.CreatedAt, &t.AnonymizedAt,
	}
}

func scanTransaction(row scanner, t *model.Transaction) error {
	return row.Scan(transactionDest(t)...)
}

// scanTransactionWithUser scans transactionColumnsT followed by the joined
// user name and email.
func scanTransactionWithUser(row scanner, t *model.TransactionWithUser) error {
	return row.Scan(append(transactionDest(&t.Transaction), &t.UserName, &t.UserEmail)...)
}

// itemColumns is the shared column list for scanItem.
const itemColumns = `id, category_id, name, price_barteamer, price_helfer, sort_order, deleted_at, created_at, updated_at`

func scanItem(row scanner, it *model.Item) error {
	return row.Scan(&it.ID, &it.CategoryID, &it.Name, &it.PriceBarteamer, &it.PriceHelfer, &it.SortOrder, &it.DeletedAt, &it.CreatedAt, &it.UpdatedAt)
}
