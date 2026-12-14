package ledger

import (
	"time"

	"github.com/schliz/deckel/internal/model"
)

// CanUndo reports whether the "Rückgängig" button may be offered for a fresh
// booking: the actor may cancel it right now (same rules as CanCancel).
func CanUndo(actor Actor, txn *model.Transaction, settings *model.Settings, mode Mode) bool {
	return CanCancel(actor, txn, settings, time.Now(), mode) == nil
}
