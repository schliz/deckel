package store

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/schliz/deckel/internal/model"
)

// ErrEmailTaken indicates that an email address already belongs to another user row.
var ErrEmailTaken = errors.New("email already in use by another user")

// ErrSubjectTaken indicates that an OIDC subject is already bound to another user row.
var ErrSubjectTaken = errors.New("subject already bound to another user")

const identityColumns = `id, email, subject, full_name, given_name, family_name,
		       is_barteamer, is_admin, is_kiosk, is_active, spending_limit_disabled,
		       created_at, updated_at`

func scanIdentity(row pgx.Row) (*model.User, string, error) {
	var u model.User
	var subject *string
	err := row.Scan(
		&u.ID, &u.Email, &subject, &u.FullName, &u.GivenName, &u.FamilyName,
		&u.IsBarteamer, &u.IsAdmin, &u.IsKiosk, &u.IsActive, &u.SpendingLimitDisabled,
		&u.CreatedAt, &u.UpdatedAt,
	)
	if err != nil {
		return nil, "", err
	}
	s := ""
	if subject != nil {
		s = *subject
	}
	return &u, s, nil
}

// GetUserBySubject returns the user bound to the OIDC subject, or ErrNotFound.
func GetUserBySubject(ctx context.Context, db DBTX, subject string) (*model.User, error) {
	u, _, err := scanIdentity(db.QueryRow(ctx,
		`SELECT `+identityColumns+` FROM users WHERE subject = $1`, subject))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("get user by subject: %w", err)
	}
	return u, nil
}

// GetUserIdentityByEmail returns the user with the email together with the
// OIDC subject bound to the row ("" if none), or ErrNotFound.
func GetUserIdentityByEmail(ctx context.Context, db DBTX, email string) (*model.User, string, error) {
	u, subject, err := scanIdentity(db.QueryRow(ctx,
		`SELECT `+identityColumns+` FROM users WHERE email = $1`, email))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, "", ErrNotFound
		}
		return nil, "", fmt.Errorf("get user by email: %w", err)
	}
	return u, subject, nil
}

// BindUserSubject sets the subject of a user row that has none yet.
// Returns ErrSubjectTaken if another row already carries the subject.
func BindUserSubject(ctx context.Context, db DBTX, id int64, subject string) error {
	_, err := db.Exec(ctx, `UPDATE users SET subject = $2 WHERE id = $1 AND subject IS NULL`, id, subject)
	if err != nil {
		if isUniqueViolation(err) {
			return ErrSubjectTaken
		}
		return fmt.Errorf("bind user subject: %w", err)
	}
	return nil
}

// UpdateUserEmail changes the email of a user. Returns ErrEmailTaken if the
// email belongs to another row.
func UpdateUserEmail(ctx context.Context, db DBTX, id int64, email string) error {
	_, err := db.Exec(ctx, `UPDATE users SET email = $2, updated_at = NOW() WHERE id = $1`, id, email)
	if err != nil {
		if isUniqueViolation(err) {
			return ErrEmailTaken
		}
		return fmt.Errorf("update user email: %w", err)
	}
	return nil
}

func isUniqueViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505"
}
