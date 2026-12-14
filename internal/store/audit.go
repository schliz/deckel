package store

import (
	"context"
	"encoding/json"
	"fmt"
	"time"
)

// AuditEvent records one administrative action. ActorUserID is nil once the
// acting user has been deleted (ON DELETE SET NULL); ActorEmail stays.
type AuditEvent struct {
	ID          int64
	CreatedAt   time.Time
	ActorUserID *int64
	ActorEmail  string
	Action      string
	TargetType  string
	TargetID    *int64
	Details     map[string]any
}

// InsertAuditEvent appends an audit event. Pass a transaction as db to write
// the event atomically with the change it describes.
func InsertAuditEvent(ctx context.Context, db DBTX, e AuditEvent) error {
	details := e.Details
	if details == nil {
		details = map[string]any{}
	}
	raw, err := json.Marshal(details)
	if err != nil {
		return fmt.Errorf("insert audit event: marshal details: %w", err)
	}
	var targetType *string
	if e.TargetType != "" {
		targetType = &e.TargetType
	}
	_, err = db.Exec(ctx, `
		INSERT INTO audit_events (actor_user_id, actor_email, action, target_type, target_id, details)
		VALUES ($1, $2, $3, $4, $5, $6)`,
		e.ActorUserID, e.ActorEmail, e.Action, targetType, e.TargetID, raw)
	if err != nil {
		return fmt.Errorf("insert audit event: %w", err)
	}
	return nil
}

// ListAuditEvents returns audit events newest first and the total count.
func ListAuditEvents(ctx context.Context, db DBTX, limit, offset int) ([]AuditEvent, int, error) {
	var total int
	if err := db.QueryRow(ctx, `SELECT COUNT(*) FROM audit_events`).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("count audit events: %w", err)
	}

	rows, err := db.Query(ctx, `
		SELECT id, created_at, actor_user_id, actor_email, action,
		       COALESCE(target_type, ''), target_id, details
		FROM audit_events
		ORDER BY created_at DESC, id DESC
		LIMIT $1 OFFSET $2`, limit, offset)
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
