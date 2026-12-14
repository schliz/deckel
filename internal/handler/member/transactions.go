package member

// Member custom-transaction mutations: the create-custom-transaction modal,
// the cancel-transaction modal, plus the handlers that book and void
// transactions. Reuses TransactionHistoryData from history.go to refresh the
// transaction list after a cancellation.

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/schliz/deckel/internal/auth"
	"github.com/schliz/deckel/internal/handler"
	"github.com/schliz/deckel/internal/ledger"
	"github.com/schliz/deckel/internal/middleware"
	"github.com/schliz/deckel/internal/model"
	"github.com/schliz/deckel/internal/money"
	"github.com/schliz/deckel/internal/store"
)

// CustomTransactionModalData is the view model for the custom transaction modal.
type CustomTransactionModalData struct {
	Settings       *model.Settings
	CSRFToken      string
	ErrorMessage   string
	IdempotencyKey string
}

// CustomTransactionModal renders the custom transaction modal.
func (h *Handler) CustomTransactionModal(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	db := h.Store.DB()

	settings, err := store.GetSettings(ctx, db)
	if err != nil {
		return fmt.Errorf("custom transaction modal: get settings: %w", err)
	}

	data := CustomTransactionModalData{
		Settings:       settings,
		CSRFToken:      middleware.CSRFTokenFromContext(ctx),
		IdempotencyKey: ledger.NewKey(),
	}

	h.Renderer.Fragment(w, r, "custom-transaction-modal", data)
	return nil
}

// CancelModalData is the view model for the cancel confirmation modal.
type CancelModalData struct {
	Transaction *model.Transaction
	CSRFToken   string
	PostURL     string
}

// CancelModal renders the cancel confirmation modal for a given transaction.
func (h *Handler) CancelModal(w http.ResponseWriter, r *http.Request) error {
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
		return fmt.Errorf("cancel modal: get transaction: %w", err)
	}

	settings, err := store.GetSettings(ctx, db)
	if err != nil {
		return fmt.Errorf("cancel modal: get settings: %w", err)
	}

	if err := ledger.CanCancel(handler.ActorFrom(user), txn, settings, time.Now(), ledger.ModeMember); err != nil {
		return err
	}

	// The page travels along so the refreshed list stays where the user was.
	data := CancelModalData{
		Transaction: txn,
		CSRFToken:   middleware.CSRFTokenFromContext(ctx),
		PostURL:     fmt.Sprintf("/transactions/%d/cancel?page=%d", id, handler.PageParam(r)),
	}

	h.Renderer.Fragment(w, r, "cancel-modal", data)
	return nil
}

// CreateCustomTransaction processes a custom transaction submission.
func (h *Handler) CreateCustomTransaction(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	user := auth.UserFromContext(ctx)
	db := h.Store.DB()

	// Fetch settings early — needed for both validation and error re-rendering.
	settings, err := store.GetSettings(ctx, db)
	if err != nil {
		return fmt.Errorf("create custom transaction: get settings: %w", err)
	}

	key := ledger.NormalizeKey(r.FormValue("idempotency_key"))

	// Re-render the modal with an inline error message.
	renderError := func(msg string) error {
		retryKey := key
		if retryKey == "" {
			retryKey = ledger.NewKey()
		}
		h.Renderer.Fragment(w, r, "custom-transaction-modal", CustomTransactionModalData{
			Settings:       settings,
			CSRFToken:      middleware.CSRFTokenFromContext(ctx),
			ErrorMessage:   msg,
			IdempotencyKey: retryKey,
		})
		return nil
	}

	description := strings.TrimSpace(r.FormValue("description"))
	if description == "" {
		return renderError("Beschreibung ist erforderlich")
	}
	if err := handler.ValidateTextLen(description, 500, "Beschreibung"); err != nil {
		var ve *handler.ValidationError
		if errors.As(err, &ve) {
			return renderError(ve.Message)
		}
		return err
	}

	amountCents, err := money.ParseEuro(r.FormValue("amount"), ledger.MaxLimitCents)
	if err != nil || amountCents <= 0 {
		return renderError("Ungültiger Betrag")
	}
	if err := ledger.CheckCustomAmount(settings, amountCents); err != nil {
		return renderError(err.Error())
	}

	booking, err := h.Ledger().CreateCustom(ctx, ledger.CustomInput{
		Actor:       handler.ActorFrom(user),
		Description: description,
		Cents:       amountCents,
		Key:         key,
	})
	if err != nil {
		return err
	}

	handler.Trigger(w, handler.EventBalanceChanged)
	h.Renderer.Fragment(w, r, "order-success", map[string]any{
		"Title":       "Buchung gespeichert!",
		"Subtitle":    description,
		"TotalAmount": amountCents,
		"Warning":     booking.NewBalance < settings.WarningLimit,
		"UndoURL":     undoURL(user, booking.Transaction, settings),
	})
	return nil
}

// CancelTransaction processes the cancellation of a transaction.
func (h *Handler) CancelTransaction(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	user := auth.UserFromContext(ctx)
	db := h.Store.DB()

	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		return &handler.NotFoundError{Message: "Transaktion nicht gefunden"}
	}

	// Eligibility is checked (again) under the row lock inside the ledger.
	if _, err := h.Ledger().Cancel(ctx, ledger.CancelInput{
		Actor: handler.ActorFrom(user),
		TxnID: id,
		Mode:  ledger.ModeMember,
	}); err != nil {
		return err
	}

	settings, err := store.GetSettings(ctx, db)
	if err != nil {
		return fmt.Errorf("cancel transaction: get settings: %w", err)
	}

	// Re-render the transaction list for the current page.
	txns, paging, err := handler.ListPage(settings.PaginationSize, handler.PageParam(r),
		func(limit, offset int) ([]model.Transaction, int, error) {
			return store.ListTransactionsByUser(ctx, db, user.ID, limit, offset)
		})
	if err != nil {
		return fmt.Errorf("cancel transaction: list transactions: %w", err)
	}

	// Initial balance carried over from anonymized transactions; only on the oldest page.
	carryover, err := store.GetUserBalanceCarryover(ctx, db, user.ID)
	if err != nil {
		return fmt.Errorf("cancel transaction: get balance carryover: %w", err)
	}

	handler.Trigger(w, handler.EventCloseModal, handler.EventBalanceChanged)

	h.Renderer.Fragment(w, r, "toast", map[string]string{
		"Type":    "success",
		"Message": "Transaktion storniert!",
	})

	h.Renderer.AppendOOB(w, "transaction-list", TransactionHistoryData{
		User:                user,
		Transactions:        txns,
		Settings:            settings,
		CSRFToken:           middleware.CSRFTokenFromContext(ctx),
		ActivePage:          "transactions",
		CancellationMinutes: settings.CancellationMinutes,
		Page:                paging.Page,
		TotalPages:          paging.TotalPages,
		BalanceCarryover:    carryover,
		ShowCarryover:       paging.ShowCarryover(carryover),
	})

	return nil
}
