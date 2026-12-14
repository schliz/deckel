package admin

import (
	"context"
	"github.com/jackc/pgx/v5"

	"github.com/schliz/deckel/internal/auth"
	"github.com/schliz/deckel/internal/handler"
	"github.com/schliz/deckel/internal/store"
)

// Handler serves all /admin/* endpoints.
type Handler struct {
	*handler.Base
}

// audit appends an audit event for an action by user. Pass the transaction as
// db when the event belongs to a database change made in that transaction.
func audit(ctx context.Context, db store.DBTX, user *auth.RequestUser, action, targetType string, targetID int64, details map[string]any) error {
	return store.InsertAuditEvent(ctx, db, handler.NewAuditEvent(user, action, targetType, targetID, details))
}

// mutate runs fn in a transaction and writes the audit event in the same
// transaction. fn returns the ID of the affected row (0 if none).
func (h *Handler) mutate(ctx context.Context, user *auth.RequestUser, action, targetType string, details map[string]any, fn func(tx pgx.Tx) (int64, error)) error {
	return h.Store.WithTx(ctx, func(tx pgx.Tx) error {
		id, err := fn(tx)
		if err != nil {
			return err
		}
		return audit(ctx, tx, user, action, targetType, id, details)
	})
}
