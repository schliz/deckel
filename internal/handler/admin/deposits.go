package admin

// Admin deposit flow: modal that prompts for an amount, plus the handler
// that books the deposit transaction and refreshes the user row and header
// stats. Uses the userRowData helper from users.go.

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/schliz/deckel/internal/auth"
	"github.com/schliz/deckel/internal/handler"
	"github.com/schliz/deckel/internal/ledger"
	"github.com/schliz/deckel/internal/middleware"
	"github.com/schliz/deckel/internal/model"
	"github.com/schliz/deckel/internal/money"
	"github.com/schliz/deckel/internal/store"
)

// DepositModal handles GET /admin/users/{id}/deposit.
func (h *Handler) DepositModal(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	db := h.Store.DB()

	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		return &handler.ValidationError{Message: "ungültige Benutzer-ID"}
	}

	user, err := store.GetUserWithBalance(ctx, db, id)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return &handler.NotFoundError{Message: "Benutzer nicht gefunden"}
		}
		return fmt.Errorf("deposit modal: get user: %w", err)
	}
	if user.IsKiosk {
		return &handler.ForbiddenError{Message: "Diese Aktion ist für Kiosk-Benutzer nicht verfügbar."}
	}

	data := map[string]any{
		"User":           user,
		"CSRFToken":      middleware.CSRFTokenFromContext(ctx),
		"IdempotencyKey": ledger.NewKey(),
	}

	h.Renderer.Fragment(w, r, "payment-modal", data)
	return nil
}

// RegisterDeposit handles POST /admin/users/{id}/deposit.
func (h *Handler) RegisterDeposit(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	reqUser := auth.UserFromContext(ctx)
	db := h.Store.DB()

	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		return &handler.ValidationError{Message: "ungültige Benutzer-ID"}
	}

	amountCents, err := money.ParseEuro(r.FormValue("amount"), ledger.MaxDepositCents)
	if err != nil || amountCents <= 0 {
		if err == nil || errors.Is(err, money.ErrSign) {
			err = money.ErrInvalid
		}
		return &handler.ValidationError{Message: err.Error()}
	}

	// Optional note, default to "Einzahlung".
	note := strings.TrimSpace(r.FormValue("note"))
	if note == "" {
		note = "Einzahlung"
	}
	if err := handler.ValidateTextLen(note, 500, "Notiz"); err != nil {
		return err
	}

	_, err = h.Ledger().Deposit(ctx, ledger.DepositInput{
		Actor:        handler.ActorFrom(reqUser),
		TargetUserID: id,
		Cents:        amountCents,
		Note:         note,
		Key:          ledger.NormalizeKey(r.FormValue("idempotency_key")),
		Hook: func(ctx context.Context, tx pgx.Tx, txn *model.Transaction) error {
			return audit(ctx, tx, reqUser, "user.deposit", "user", id, map[string]any{
				"amount_cents":   amountCents,
				"transaction_id": txn.ID,
			})
		},
	})
	if err != nil {
		return err
	}

	// Render user row as primary body (swapped into hx-target via outerHTML).
	ub, err := store.GetUserWithBalance(ctx, db, id)
	if err != nil {
		return fmt.Errorf("register deposit: fetch user: %w", err)
	}

	handler.Trigger(w, handler.EventCloseModal, handler.EventBalanceChanged)
	h.Renderer.Fragment(w, r, "user-row", userRowData(*ub, reqUser.ID))
	h.Renderer.AppendOOB(w, "toast", map[string]string{
		"Type":    "success",
		"Message": "Einzahlung gebucht!",
	})
	return nil
}
