package member

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"

	"github.com/schliz/deckel/internal/auth"
	"github.com/schliz/deckel/internal/handler"
	"github.com/schliz/deckel/internal/ledger"
	"github.com/schliz/deckel/internal/middleware"
	"github.com/schliz/deckel/internal/model"
	"github.com/schliz/deckel/internal/store"
)

// OrderModalData is the view model for the order confirmation modal.
type OrderModalData struct {
	Item           *model.Item
	User           *auth.RequestUser
	MaxQuantity    int
	CSRFToken      string
	IdempotencyKey string
}

// OrderModal renders the order confirmation modal for a given item.
func (h *Handler) OrderModal(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	user := auth.UserFromContext(ctx)
	db := h.Store.DB()

	// Extract item ID from URL path.
	idStr := r.PathValue("id")
	id, err := strconv.ParseInt(idStr, 10, 64)
	if err != nil {
		return &handler.NotFoundError{Message: "Artikel nicht gefunden"}
	}

	// Fetch item from DB.
	item, err := store.GetItem(ctx, db, id)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return &handler.NotFoundError{Message: "Artikel nicht gefunden"}
		}
		return fmt.Errorf("order modal: get item: %w", err)
	}

	// Return 404 if soft-deleted.
	if item.DeletedAt != nil {
		return &handler.NotFoundError{Message: "Artikel nicht gefunden"}
	}

	// Fetch settings for max_item_quantity.
	settings, err := store.GetSettings(ctx, db)
	if err != nil {
		return fmt.Errorf("order modal: get settings: %w", err)
	}

	data := OrderModalData{
		Item:           item,
		User:           user,
		MaxQuantity:    settings.MaxItemQuantity,
		CSRFToken:      middleware.CSRFTokenFromContext(ctx),
		IdempotencyKey: ledger.NewKey(),
	}

	h.Renderer.Fragment(w, r, "order-modal", data)
	return nil
}

// PlaceOrder processes an order submission: validates input and books the
// purchase through the ledger (spending limit checked under the user row
// lock). It responds with the success overlay and triggers a header-stats
// refresh.
func (h *Handler) PlaceOrder(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	user := auth.UserFromContext(ctx)

	itemID, err := strconv.ParseInt(r.FormValue("item_id"), 10, 64)
	if err != nil {
		return &handler.ValidationError{Message: "Ungültige Artikel-ID"}
	}
	quantity, err := strconv.Atoi(r.FormValue("quantity"))
	if err != nil || quantity < 1 {
		return &handler.ValidationError{Message: "Ungültige Menge"}
	}

	booking, err := h.Ledger().PlaceOrder(ctx, ledger.OrderInput{
		Actor:        handler.ActorFrom(user),
		TargetUserID: user.ID,
		ItemID:       itemID,
		Quantity:     quantity,
		Key:          ledger.NormalizeKey(r.FormValue("idempotency_key")),
	})
	if err != nil {
		return err
	}

	settings, err := store.GetSettings(ctx, h.Store.DB())
	if err != nil {
		return fmt.Errorf("place order: get settings: %w", err)
	}

	txn := booking.Transaction
	handler.Trigger(w, handler.EventBalanceChanged)
	h.Renderer.Fragment(w, r, "order-success", map[string]any{
		"Title":       "Bestellung gebucht!",
		"Subtitle":    fmt.Sprintf("%dx %s", derefInt(txn.Quantity), derefStr(txn.ItemTitle)),
		"TotalAmount": -txn.Amount,
		"Warning":     booking.NewBalance < settings.WarningLimit,
		"UndoURL":     undoURL(user, txn, settings),
	})
	return nil
}

func derefInt(p *int) int {
	if p == nil {
		return 0
	}
	return *p
}

func derefStr(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

// undoURL returns the cancel endpoint for the "Rückgängig" button of the
// success dialog, or "" if the booking can no longer be cancelled by the user.
func undoURL(user *auth.RequestUser, txn *model.Transaction, settings *model.Settings) string {
	if !ledger.CanUndo(handler.ActorFrom(user), txn, settings, ledger.ModeMember) {
		return ""
	}
	return fmt.Sprintf("/transactions/%d/cancel", txn.ID)
}
