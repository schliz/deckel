package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

// jobLockNamespace is the first key of the two-int advisory lock taken per
// job ("jobs" as ASCII); the second key is hashtext(job name).
const jobLockNamespace int32 = 0x6a6f6273

// GetJobLastRun returns when the named job last completed. ok is false if it
// never ran.
func GetJobLastRun(ctx context.Context, db DBTX, name string) (last time.Time, ok bool, err error) {
	err = db.QueryRow(ctx, `SELECT last_run_at FROM job_runs WHERE name = $1`, name).Scan(&last)
	if errors.Is(err, pgx.ErrNoRows) {
		return time.Time{}, false, nil
	}
	if err != nil {
		return time.Time{}, false, fmt.Errorf("get job run %q: %w", name, err)
	}
	return last, true, nil
}

// SetJobLastRun records that the named job completed at at.
func SetJobLastRun(ctx context.Context, db DBTX, name string, at time.Time) error {
	_, err := db.Exec(ctx, `
		INSERT INTO job_runs (name, last_run_at) VALUES ($1, $2)
		ON CONFLICT (name) DO UPDATE SET last_run_at = EXCLUDED.last_run_at`, name, at)
	if err != nil {
		return fmt.Errorf("set job run %q: %w", name, err)
	}
	return nil
}

// TryJobLock tries to take the session-level advisory lock of the named job on
// a dedicated connection. If another process holds it, ok is false. Call
// release (always non-nil when err == nil) to unlock and return the
// connection; the lock is also dropped if the connection dies.
func (s *Store) TryJobLock(ctx context.Context, name string) (release func(), ok bool, err error) {
	conn, err := s.pool.Acquire(ctx)
	if err != nil {
		return nil, false, fmt.Errorf("acquire connection: %w", err)
	}
	var got bool
	if err := conn.QueryRow(ctx, `SELECT pg_try_advisory_lock($1, hashtext($2))`, jobLockNamespace, name).Scan(&got); err != nil {
		conn.Release()
		return nil, false, fmt.Errorf("try job lock %q: %w", name, err)
	}
	if !got {
		conn.Release()
		return func() {}, false, nil
	}
	return func() {
		// Use a fresh context: ctx may already be cancelled (shutdown).
		uctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if _, err := conn.Exec(uctx, `SELECT pg_advisory_unlock($1, hashtext($2))`, jobLockNamespace, name); err != nil {
			// Do not return a connection with a possibly held lock to the pool.
			_ = conn.Conn().Close(uctx)
		}
		conn.Release()
	}, true, nil
}
