package kiosk

// Cancellation flow for kiosk-created transactions: confirmation modal plus
// the cancel mutation that re-renders the history list.

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/schliz/deckel/internal/auth"
	"github.com/schliz/deckel/internal/handler"
	"github.com/schliz/deckel/internal/ledger"
	"github.com/schliz/deckel/internal/middleware"
	"github.com/schliz/deckel/internal/model"
	"github.com/schliz/deckel/internal/store"
)

// KioskCancelModal renders the cancel confirmation modal for a kiosk transaction.
func (h *Handler) KioskCancelModal(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	user := auth.UserFromContext(ctx)
	db := h.Store.DB()

	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		return &handler.NotFoundError{Message: "Transaktion nicht gefunden"}
	}

	txn, err := store.GetTransaction(ctx, db, id)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return &handler.NotFoundError{Message: "Transaktion nicht gefunden"}
		}
		return fmt.Errorf("kiosk cancel modal: get transaction: %w", err)
	}

	settings, err := store.GetSettings(ctx, db)
	if err != nil {
		return fmt.Errorf("kiosk cancel modal: get settings: %w", err)
	}

	if err := ledger.CanCancel(handler.ActorFrom(user), txn, settings, time.Now(), ledger.ModeKiosk); err != nil {
		return err
	}

	// We need the user name for the modal display. CanCancel guarantees UserID != nil.
	targetUser, err := store.GetUserWithBalance(ctx, db, *txn.UserID)
	if err != nil {
		return fmt.Errorf("kiosk cancel modal: get target user: %w", err)
	}

	data := map[string]any{
		"Transaction": struct {
			*model.Transaction
			UserName string
		}{txn, targetUser.FullName},
		"CSRFToken": middleware.CSRFTokenFromContext(ctx),
	}

	h.Renderer.Fragment(w, r, "kiosk-cancel-modal", data)
	return nil
}

// KioskCancelTransaction processes the cancellation of a kiosk-created transaction.
func (h *Handler) KioskCancelTransaction(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	user := auth.UserFromContext(ctx)
	db := h.Store.DB()

	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		return &handler.NotFoundError{Message: "Transaktion nicht gefunden"}
	}

	if _, err := h.Ledger().Cancel(ctx, ledger.CancelInput{
		Actor: handler.ActorFrom(user),
		TxnID: id,
		Mode:  ledger.ModeKiosk,
	}); err != nil {
		return err
	}

	settings, err := store.GetSettings(ctx, db)
	if err != nil {
		return fmt.Errorf("kiosk cancel: get settings: %w", err)
	}

	// Re-render the kiosk history list.
	txns, err := store.ListTransactionsByCreator(ctx, db, user.ID, 20)
	if err != nil {
		return fmt.Errorf("kiosk cancel: list transactions: %w", err)
	}

	handler.Trigger(w, handler.EventCloseModal)

	h.Renderer.Fragment(w, r, "toast", map[string]string{
		"Type":    "success",
		"Message": "Transaktion storniert!",
	})

	h.Renderer.AppendOOB(w, "kiosk-history-list", map[string]any{
		"Transactions": txns,
		"Settings":     settings,
		"KioskUserID":  user.ID,
		"OOB":          true,
	})

	return nil
}
