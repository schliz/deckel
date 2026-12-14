package store

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/schliz/deckel/internal/model"
)

// User list filters accepted by UserListQuery.Filter.
const (
	UserFilterAll       = "all"
	UserFilterActive    = "active"
	UserFilterInactive  = "inactive"
	UserFilterBarteamer = "barteamer"
	UserFilterNegative  = "negative"
	UserFilterWarning   = "warning"
	UserFilterKiosk     = "kiosk"
)

// User list sort keys accepted by UserListQuery.Sort.
const (
	UserSortName    = "name"
	UserSortBalance = "balance"
	UserSortCreated = "created"
)

// Sort directions.
const (
	SortAsc  = "asc"
	SortDesc = "desc"
)

var (
	userFilters = []string{UserFilterAll, UserFilterActive, UserFilterInactive,
		UserFilterBarteamer, UserFilterNegative, UserFilterWarning, UserFilterKiosk}
	userSortColumns = map[string]string{
		UserSortName:    "u.full_name",
		UserSortBalance: "balance",
		UserSortCreated: "u.created_at",
	}
)

// NormalizeUserFilter returns f if it is a known filter, else "all".
func NormalizeUserFilter(f string) string {
	for _, k := range userFilters {
		if f == k {
			return f
		}
	}
	return UserFilterAll
}

// NormalizeUserSort returns a whitelisted sort key and direction. Unknown
// values fall back to the historical default: balance ascending.
func NormalizeUserSort(sort, dir string) (string, string) {
	if _, ok := userSortColumns[sort]; !ok {
		return UserSortBalance, SortAsc
	}
	if dir != SortDesc {
		dir = SortAsc
	}
	return sort, dir
}

// EscapeLike escapes the LIKE wildcards in s (backslash is Postgres' default
// escape character), so user input is matched literally.
func EscapeLike(s string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(s)
}

// UserListQuery describes one page of the admin user list. Filter, Sort and
// Dir are whitelisted by the store; Search is matched against name and email.
type UserListQuery struct {
	Search       string
	Filter       string
	Sort         string
	Dir          string
	WarningLimit int64 // balance threshold for UserFilterWarning
	Limit        int
	Offset       int
}

// where builds the WHERE clause and its arguments.
func (q UserListQuery) where() (string, []any) {
	var conds []string
	var args []any
	if s := strings.TrimSpace(q.Search); s != "" {
		args = append(args, "%"+EscapeLike(s)+"%")
		conds = append(conds, fmt.Sprintf("(u.full_name ILIKE $%d OR u.email ILIKE $%d)", len(args), len(args)))
	}
	switch NormalizeUserFilter(q.Filter) {
	case UserFilterActive:
		conds = append(conds, "u.is_active = TRUE")
	case UserFilterInactive:
		conds = append(conds, "u.is_active = FALSE")
	case UserFilterBarteamer:
		conds = append(conds, "u.is_barteamer = TRUE", "u.is_kiosk = FALSE")
	case UserFilterNegative:
		conds = append(conds, "u.is_kiosk = FALSE", userBalanceExpr+" < 0")
	case UserFilterWarning:
		args = append(args, q.WarningLimit)
		conds = append(conds, "u.is_kiosk = FALSE", fmt.Sprintf("%s < $%d", userBalanceExpr, len(args)))
	case UserFilterKiosk:
		conds = append(conds, "u.is_kiosk = TRUE")
	}
	if len(conds) == 0 {
		return "", args
	}
	return "WHERE " + strings.Join(conds, " AND "), args
}

// SearchUsersWithBalance returns one page of users matching q and the total
// number of matches. Ties are broken by id so paging is stable.
func SearchUsersWithBalance(ctx context.Context, db DBTX, q UserListQuery) ([]model.UserWithBalance, int, error) {
	where, args := q.where()

	var total int
	if err := db.QueryRow(ctx, `SELECT COUNT(*) FROM users u `+where, args...).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("count users: %w", err)
	}

	sortKey, dir := NormalizeUserSort(q.Sort, q.Dir)
	order := userSortColumns[sortKey] + " " + strings.ToUpper(dir) + ", u.id ASC"
	args = append(args, q.Limit, q.Offset)
	rows, err := db.Query(ctx, fmt.Sprintf(`
		SELECT `+userColumnsU+`, `+userBalanceExpr+` AS balance
		FROM users u
		%s
		ORDER BY %s
		LIMIT $%d OFFSET $%d`, where, order, len(args)-1, len(args)), args...)
	if err != nil {
		return nil, 0, fmt.Errorf("search users: %w", err)
	}
	defer rows.Close()

	users, err := collectUsersWithBalance(rows)
	if err != nil {
		return nil, 0, err
	}
	return users, total, nil
}

// ListAuditEventsByAction is ListAuditEvents with an optional exact action
// filter (empty = all actions).
func ListAuditEventsByAction(ctx context.Context, db DBTX, action string, limit, offset int) ([]AuditEvent, int, error) {
	var total int
	if err := db.QueryRow(ctx, `SELECT COUNT(*) FROM audit_events WHERE $1 = '' OR action = $1`, action).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("count audit events: %w", err)
	}
	rows, err := db.Query(ctx, `
		SELECT id, created_at, actor_user_id, actor_email, action,
		       COALESCE(target_type, ''), target_id, details
		FROM audit_events
		WHERE $1 = '' OR action = $1
		ORDER BY created_at DESC, id DESC
		LIMIT $2 OFFSET $3`, action, limit, offset)
	if err != nil {
		return nil, 0, fmt.Errorf("list audit events: %w", err)
	}
	defer rows.Close()

	var events []AuditEvent
	for rows.Next() {
		var e AuditEvent
		var raw []byte
		if err := rows.Scan(&e.ID, &e.CreatedAt, &e.ActorUserID, &e.ActorEmail, &e.Action,
			&e.TargetType, &e.TargetID, &raw); err != nil {
			return nil, 0, fmt.Errorf("scan audit event: %w", err)
		}
		if len(raw) > 0 {
			if err := json.Unmarshal(raw, &e.Details); err != nil {
				return nil, 0, fmt.Errorf("decode audit details: %w", err)
			}
		}
		events = append(events, e)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, fmt.Errorf("iterate audit events: %w", err)
	}
	return events, total, nil
}

// StatementLine is one user's totals for a statement period.
type StatementLine struct {
	User         model.User
	Purchases    int64 // sum of purchase amounts (negative)
	Deposits     int64 // sum of deposit amounts (positive)
	Other        int64 // everything else (cancellations, corrections)
	Count        int
	ClosingCents int64 // balance at the end of the period
}

// MonthlyStatements returns, for every active non-kiosk user with at least one
// non-anonymized transaction in [from, to), the period totals and the closing
// balance (carryover + all transactions before to).
func MonthlyStatements(ctx context.Context, db DBTX, from, to time.Time) ([]StatementLine, error) {
	rows, err := db.Query(ctx, `
		SELECT `+userColumnsU+`,
		       COALESCE(SUM(t.amount) FILTER (WHERE t.type = 'purchase'), 0),
		       COALESCE(SUM(t.amount) FILTER (WHERE t.type = 'deposit'), 0),
		       COALESCE(SUM(t.amount) FILTER (WHERE t.type NOT IN ('purchase', 'deposit')), 0),
		       COUNT(t.id),
		       u.balance_carryover + COALESCE((SELECT SUM(a.amount) FROM transactions a
		                                       WHERE a.user_id = u.id AND a.created_at < $2), 0)
		FROM users u
		JOIN transactions t ON t.user_id = u.id AND t.created_at >= $1 AND t.created_at < $2
		WHERE u.is_active = TRUE AND u.is_kiosk = FALSE
		GROUP BY u.id
		ORDER BY u.full_name, u.id`, from, to)
	if err != nil {
		return nil, fmt.Errorf("monthly statements: %w", err)
	}
	defer rows.Close()

	var out []StatementLine
	for rows.Next() {
		var l StatementLine
		u := &l.User
		if err := rows.Scan(
			&u.ID, &u.Email, &u.FullName, &u.GivenName, &u.FamilyName,
			&u.IsBarteamer, &u.IsAdmin, &u.IsKiosk, &u.IsActive, &u.SpendingLimitDisabled,
			&u.CreatedAt, &u.UpdatedAt,
			&l.Purchases, &l.Deposits, &l.Other, &l.Count, &l.ClosingCents,
		); err != nil {
			return nil, fmt.Errorf("scan statement: %w", err)
		}
		out = append(out, l)
	}
	return out, rows.Err()
}
