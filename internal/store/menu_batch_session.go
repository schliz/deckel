package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

// MenuBatchSessionTTL is how long an uploaded batch preview stays applicable.
const MenuBatchSessionTTL = 30 * time.Minute

// SaveMenuBatchSession stores a preview payload (JSON) under token and removes
// sessions that have expired.
func SaveMenuBatchSession(ctx context.Context, db DBTX, token string, createdBy int64, payload []byte) error {
	if _, err := db.Exec(ctx, `DELETE FROM menu_batch_sessions WHERE created_at < NOW() - make_interval(secs => $1)`,
		MenuBatchSessionTTL.Seconds()); err != nil {
		return fmt.Errorf("cleanup menu batch sessions: %w", err)
	}
	_, err := db.Exec(ctx, `INSERT INTO menu_batch_sessions (token, created_by, payload) VALUES ($1, $2, $3)`,
		token, createdBy, payload)
	if err != nil {
		return fmt.Errorf("save menu batch session: %w", err)
	}
	return nil
}

// TakeMenuBatchSession deletes and returns the payload for token, provided it
// was created by createdBy and has not expired. Otherwise ErrNotFound.
func TakeMenuBatchSession(ctx context.Context, db DBTX, token string, createdBy int64) ([]byte, error) {
	var payload []byte
	err := db.QueryRow(ctx, `
		DELETE FROM menu_batch_sessions
		WHERE token = $1 AND created_by = $2 AND created_at >= NOW() - make_interval(secs => $3)
		RETURNING payload`, token, createdBy, MenuBatchSessionTTL.Seconds()).Scan(&payload)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("take menu batch session: %w", err)
	}
	return payload, nil
}
