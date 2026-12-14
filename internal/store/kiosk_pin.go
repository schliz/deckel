package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

// KioskPinState is the kiosk PIN data of a user.
type KioskPinState struct {
	Hash           *string
	FailedAttempts int
	LockedUntil    *time.Time
}

// LockKioskPin reads the user's PIN state with a FOR UPDATE lock; it must run
// inside a transaction. Returns ErrNotFound if the user does not exist.
func LockKioskPin(ctx context.Context, db DBTX, userID int64) (*KioskPinState, error) {
	var s KioskPinState
	err := db.QueryRow(ctx, `
		SELECT kiosk_pin_hash, kiosk_pin_failed_attempts, kiosk_pin_locked_until
		FROM users WHERE id = $1 FOR UPDATE`, userID).Scan(&s.Hash, &s.FailedAttempts, &s.LockedUntil)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("lock kiosk pin: %w", err)
	}
	return &s, nil
}

// SetKioskPinHash stores a new PIN hash (or removes the PIN if hash is nil)
// and clears the failed-attempt counter and lock.
func SetKioskPinHash(ctx context.Context, db DBTX, userID int64, hash *string) error {
	tag, err := db.Exec(ctx, `
		UPDATE users SET kiosk_pin_hash = $2, kiosk_pin_failed_attempts = 0, kiosk_pin_locked_until = NULL
		WHERE id = $1`, userID, hash)
	if err != nil {
		return fmt.Errorf("set kiosk pin: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// SetKioskPinAttempts stores the failed-attempt counter and lock end.
func SetKioskPinAttempts(ctx context.Context, db DBTX, userID int64, failed int, lockedUntil *time.Time) error {
	_, err := db.Exec(ctx, `
		UPDATE users SET kiosk_pin_failed_attempts = $2, kiosk_pin_locked_until = $3
		WHERE id = $1`, userID, failed, lockedUntil)
	if err != nil {
		return fmt.Errorf("set kiosk pin attempts: %w", err)
	}
	return nil
}

// HasKioskPin reports whether the user has a kiosk PIN.
func HasKioskPin(ctx context.Context, db DBTX, userID int64) (bool, error) {
	var has bool
	err := db.QueryRow(ctx, `SELECT kiosk_pin_hash IS NOT NULL FROM users WHERE id = $1`, userID).Scan(&has)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return false, ErrNotFound
		}
		return false, fmt.Errorf("has kiosk pin: %w", err)
	}
	return has, nil
}

// ListKioskPinUserIDs returns the IDs of all users with a kiosk PIN.
func ListKioskPinUserIDs(ctx context.Context, db DBTX) (map[int64]bool, error) {
	rows, err := db.Query(ctx, `SELECT id FROM users WHERE kiosk_pin_hash IS NOT NULL`)
	if err != nil {
		return nil, fmt.Errorf("list kiosk pin users: %w", err)
	}
	defer rows.Close()
	out := map[int64]bool{}
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("scan kiosk pin user: %w", err)
		}
		out[id] = true
	}
	return out, rows.Err()
}
