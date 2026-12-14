package kiosk

// Kiosk order confirmation and submission. Renders the per-user/per-item
// confirmation page and processes the actual purchase transaction.

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"

	"github.com/schliz/deckel/internal/auth"
	"github.com/schliz/deckel/internal/handler"
	"github.com/schliz/deckel/internal/ledger"
	"github.com/schliz/deckel/internal/middleware"
	"github.com/schliz/deckel/internal/store"
)

// KioskConfirm renders the order confirmation page for a kiosk order.
func (h *Handler) KioskConfirm(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	db := h.Store.DB()

	itemID, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		return &handler.NotFoundError{Message: "Artikel nicht gefunden"}
	}

	userID, err := strconv.ParseInt(r.PathValue("uid"), 10, 64)
	if err != nil {
		return &handler.NotFoundError{Message: "Benutzer nicht gefunden"}
	}

	item, err := store.GetItem(ctx, db, itemID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return &handler.NotFoundError{Message: "Artikel nicht gefunden"}
		}
		return fmt.Errorf("kiosk confirm: get item: %w", err)
	}
	if item.DeletedAt != nil {
		return &handler.NotFoundError{Message: "Artikel nicht gefunden"}
	}

	targetUser, err := store.GetUserWithBalance(ctx, db, userID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return &handler.NotFoundError{Message: "Benutzer nicht gefunden"}
		}
		return fmt.Errorf("kiosk confirm: get user: %w", err)
	}

	settings, err := store.GetSettings(ctx, db)
	if err != nil {
		return fmt.Errorf("kiosk confirm: get settings: %w", err)
	}

	if err := ledger.CheckKioskTarget(&targetUser.User); err != nil {
		return err
	}

	unitPrice := ledger.UnitPrice(targetUser.IsBarteamer, item)
	isBlocked := ledger.IsBlocked(settings, targetUser.SpendingLimitDisabled, targetUser.Balance)
	isLowBalance := targetUser.Balance < settings.WarningLimit

	hasPin, err := store.HasKioskPin(ctx, db, userID)
	if err != nil {
		return fmt.Errorf("kiosk confirm: kiosk pin: %w", err)
	}

	data := map[string]any{
		"HasPin":         hasPin,
		"Item":           item,
		"TargetUser":     targetUser,
		"UnitPrice":      unitPrice,
		"Settings":       settings,
		"CSRFToken":      middleware.CSRFTokenFromContext(ctx),
		"IsBlocked":      isBlocked,
		"IsLowBalance":   isLowBalance,
		"IdempotencyKey": ledger.NewKey(),
	}

	h.Renderer.Page(w, r, "kiosk/confirm", data)
	return nil
}

// KioskPlaceOrder processes a kiosk order submission.
func (h *Handler) KioskPlaceOrder(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	kioskUser := auth.UserFromContext(ctx)

	itemID, err := strconv.ParseInt(r.FormValue("item_id"), 10, 64)
	if err != nil {
		return &handler.ValidationError{Message: "Ungültige Artikel-ID"}
	}
	userID, err := strconv.ParseInt(r.FormValue("user_id"), 10, 64)
	if err != nil {
		return &handler.ValidationError{Message: "Ungültige Benutzer-ID"}
	}
	quantity, err := strconv.Atoi(r.FormValue("quantity"))
	if err != nil || quantity < 1 {
		return &handler.ValidationError{Message: "Ungültige Menge"}
	}

	// Users with a kiosk PIN must enter it; verified before anything is booked.
	if err := h.Ledger().VerifyKioskPin(ctx, userID, r.FormValue("pin")); err != nil {
		return err
	}

	booking, err := h.Ledger().PlaceOrder(ctx, ledger.OrderInput{
		Actor:        handler.ActorFrom(kioskUser),
		TargetUserID: userID,
		ItemID:       itemID,
		Quantity:     quantity,
		Kiosk:        true,
		Key:          ledger.NormalizeKey(r.FormValue("idempotency_key")),
	})
	if err != nil {
		return err
	}

	settings, err := store.GetSettings(ctx, h.Store.DB())
	if err != nil {
		return fmt.Errorf("kiosk place order: get settings: %w", err)
	}

	txn := booking.Transaction
	qty, title := 0, ""
	if txn.Quantity != nil {
		qty = *txn.Quantity
	}
	if txn.ItemTitle != nil {
		title = *txn.ItemTitle
	}

	undoURL := ""
	if ledger.CanUndo(handler.ActorFrom(kioskUser), txn, settings, ledger.ModeKiosk) {
		undoURL = fmt.Sprintf("/kiosk/transactions/%d/cancel", txn.ID)
	}
	h.Renderer.Fragment(w, r, "kiosk-success", map[string]any{
		"Title":       "Bestellung gebucht!",
		"Subtitle":    fmt.Sprintf("%dx %s", qty, title),
		"UserName":    booking.Target.FullName,
		"TotalAmount": -txn.Amount,
		"NewBalance":  booking.NewBalance,
		"Warning":     booking.NewBalance < settings.WarningLimit,
		"UndoURL":     undoURL,
		// Kiosk privacy mode: the dialog is visible to everyone at the bar.
		"HideBalance": settings.KioskHideBalances,
	})
	return nil
}
