package admin

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/schliz/deckel/internal/auth"
	"github.com/schliz/deckel/internal/handler"
	"github.com/schliz/deckel/internal/ledger"
	"github.com/schliz/deckel/internal/middleware"
	"github.com/schliz/deckel/internal/model"
	"github.com/schliz/deckel/internal/store"
)

// AdminTransactionsPageData is the view model for the admin transaction list page.
type AdminTransactionsPageData struct {
	User              *auth.RequestUser
	Transactions      []model.TransactionWithUser
	Settings          *model.Settings
	CSRFToken         string
	ActivePage        string
	Page              int
	TotalPages        int
	LowBalanceWarning bool
}

// AdminTransactionList renders the paginated admin transaction list (newest first).
func (h *Handler) AdminTransactionList(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	user := auth.UserFromContext(ctx)
	db := h.Store.DB()

	// Fetch settings for pagination size.
	settings, err := store.GetSettings(ctx, db)
	if err != nil {
		return fmt.Errorf("admin transaction list: get settings: %w", err)
	}

	// Fetch paginated transactions with user info.
	transactions, paging, err := handler.ListPage(settings.PaginationSize, handler.PageParam(r),
		func(limit, offset int) ([]model.TransactionWithUser, int, error) {
			return store.ListAllTransactions(ctx, db, limit, offset)
		})
	if err != nil {
		return fmt.Errorf("admin transaction list: list transactions: %w", err)
	}

	data := AdminTransactionsPageData{
		User:              user,
		Transactions:      transactions,
		Settings:          settings,
		CSRFToken:         middleware.CSRFTokenFromContext(ctx),
		ActivePage:        "admin-transactions",
		Page:              paging.Page,
		TotalPages:        paging.TotalPages,
		LowBalanceWarning: handler.IsLowBalance(user, settings),
	}

	if handler.IsHTMX(r) {
		h.Renderer.Fragment(w, r, "admin-transaction-list", data)
		return nil
	}

	h.Renderer.Page(w, r, "admin/transactions", data)
	return nil
}

// AdminUserTransactionsPageData is the view model for the admin single-user
// transaction list page, which also surfaces the synthetic "Anfangsbestand"
// (initial balance) carried over from anonymized transactions.
type AdminUserTransactionsPageData struct {
	User              *auth.RequestUser
	TargetUser        *model.UserWithBalance
	Transactions      []model.Transaction
	Settings          *model.Settings
	CSRFToken         string
	ActivePage        string
	Page              int
	TotalPages        int
	LowBalanceWarning bool
	ShowCarryover     bool
}

// AdminUserTransactionList renders the paginated transaction list for a single user.
func (h *Handler) AdminUserTransactionList(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	user := auth.UserFromContext(ctx)
	db := h.Store.DB()

	idStr := r.PathValue("id")
	id, err := strconv.ParseInt(idStr, 10, 64)
	if err != nil {
		return &handler.NotFoundError{Message: "Benutzer nicht gefunden"}
	}

	targetUser, err := store.GetUserWithBalance(ctx, db, id)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return &handler.NotFoundError{Message: "Benutzer nicht gefunden"}
		}
		return fmt.Errorf("admin user transaction list: get user with balance: %w", err)
	}

	// Fetch settings for pagination size.
	settings, err := store.GetSettings(ctx, db)
	if err != nil {
		return fmt.Errorf("admin user transaction list: get settings: %w", err)
	}

	// Fetch paginated transactions for the target user.
	transactions, paging, err := handler.ListPage(settings.PaginationSize, handler.PageParam(r),
		func(limit, offset int) ([]model.Transaction, int, error) {
			return store.ListTransactionsByUser(ctx, db, id, limit, offset)
		})
	if err != nil {
		return fmt.Errorf("admin user transaction list: list transactions: %w", err)
	}

	data := AdminUserTransactionsPageData{
		User:              user,
		TargetUser:        targetUser,
		Transactions:      transactions,
		Settings:          settings,
		CSRFToken:         middleware.CSRFTokenFromContext(ctx),
		ActivePage:        "admin-users",
		Page:              paging.Page,
		TotalPages:        paging.TotalPages,
		LowBalanceWarning: handler.IsLowBalance(user, settings),
		ShowCarryover:     paging.ShowCarryover(targetUser.BalanceCarryover),
	}

	if handler.IsHTMX(r) {
		h.Renderer.Fragment(w, r, "admin-user-transaction-list", data)
		return nil
	}

	h.Renderer.Page(w, r, "admin/user_transactions", data)
	return nil
}

// AdminCancelModalData is the view model for the admin cancel confirmation modal.
type AdminCancelModalData struct {
	Transaction *model.Transaction
	UserName    string
	CSRFToken   string
	ListTarget  string
	PostURL     string
}

// AdminCancelModal renders the cancel confirmation modal for an admin cancelling any transaction.
func (h *Handler) AdminCancelModal(w http.ResponseWriter, r *http.Request) error {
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
		return fmt.Errorf("admin cancel modal: get transaction: %w", err)
	}

	settings, err := store.GetSettings(ctx, db)
	if err != nil {
		return fmt.Errorf("admin cancel modal: get settings: %w", err)
	}

	if err := ledger.CanCancel(handler.ActorFrom(user), txn, settings, time.Now(), ledger.ModeAdmin); err != nil {
		return err
	}

	// Get user name for display. CanCancel guarantees UserID != nil.
	target, err := store.GetUserWithBalance(ctx, db, *txn.UserID)
	if err != nil {
		return fmt.Errorf("admin cancel modal: get user: %w", err)
	}

	// The cancel confirmation is used both from the global admin transaction
	// list and from a single user's transaction list; the origin query param
	// tells us which list to target and refresh on submit. Either way the page
	// travels along so the refreshed list stays where the admin was.
	page := handler.PageParam(r)
	listTarget := "#admin-transaction-list"
	postURL := fmt.Sprintf("/admin/transactions/%d/cancel?page=%d", id, page)
	if r.URL.Query().Get("origin") == "user" {
		listTarget = "#admin-user-transaction-list"
		postURL = fmt.Sprintf("/admin/transactions/%d/cancel?origin=user&page=%d", id, page)
	}

	data := AdminCancelModalData{
		Transaction: txn,
		UserName:    target.FullName,
		CSRFToken:   middleware.CSRFTokenFromContext(ctx),
		ListTarget:  listTarget,
		PostURL:     postURL,
	}

	h.Renderer.Fragment(w, r, "admin-cancel-modal", data)
	return nil
}

// AdminCancelTransaction processes the cancellation of any transaction by an admin.
func (h *Handler) AdminCancelTransaction(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	user := auth.UserFromContext(ctx)
	db := h.Store.DB()

	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		return &handler.NotFoundError{Message: "Transaktion nicht gefunden"}
	}

	// Eligibility is checked (again) under the row lock inside the ledger;
	// the audit event is written in the same transaction.
	orig, err := h.Ledger().Cancel(ctx, ledger.CancelInput{
		Actor: handler.ActorFrom(user),
		TxnID: id,
		Mode:  ledger.ModeAdmin,
		Hook: func(ctx context.Context, tx pgx.Tx, txn *model.Transaction) error {
			details := map[string]any{"amount_cents": txn.Amount, "type": txn.Type}
			if txn.UserID != nil {
				details["user_id"] = *txn.UserID
			}
			return audit(ctx, tx, user, "transaction.cancel", "transaction", txn.ID, details)
		},
	})
	if err != nil {
		return err
	}

	settings, err := store.GetSettings(ctx, db)
	if err != nil {
		return fmt.Errorf("admin cancel transaction: get settings: %w", err)
	}

	// Re-render the transaction list for the current page. The origin query
	// param determines whether this was triggered from the global admin
	// transaction list or from a single user's transaction list.
	limit := settings.PaginationSize
	page := handler.PageParam(r)

	handler.Trigger(w, handler.EventCloseModal, handler.EventBalanceChanged)

	h.Renderer.Fragment(w, r, "toast", map[string]string{
		"Type":    "success",
		"Message": "Transaktion storniert!",
	})

	if r.URL.Query().Get("origin") == "user" {
		userID := *orig.UserID

		targetUser, err := store.GetUserWithBalance(ctx, db, userID)
		if err != nil {
			return fmt.Errorf("admin cancel transaction: get user with balance: %w", err)
		}

		transactions, paging, err := handler.ListPage(limit, page,
			func(limit, offset int) ([]model.Transaction, int, error) {
				return store.ListTransactionsByUser(ctx, db, userID, limit, offset)
			})
		if err != nil {
			return fmt.Errorf("admin cancel transaction: list transactions by user: %w", err)
		}

		// The target user's balance is shown in the page header, outside the
		// swapped list, so it needs its own OOB update.
		h.Renderer.AppendOOB(w, "admin-user-balance", map[string]any{
			"Balance": targetUser.Balance,
			"OOB":     true,
		})

		h.Renderer.AppendOOB(w, "admin-user-transaction-list", AdminUserTransactionsPageData{
			User:          user,
			TargetUser:    targetUser,
			Transactions:  transactions,
			Settings:      settings,
			CSRFToken:     middleware.CSRFTokenFromContext(ctx),
			ActivePage:    "admin-users",
			Page:          paging.Page,
			TotalPages:    paging.TotalPages,
			ShowCarryover: paging.ShowCarryover(targetUser.BalanceCarryover),
		})
		return nil
	}

	transactions, paging, err := handler.ListPage(limit, page,
		func(limit, offset int) ([]model.TransactionWithUser, int, error) {
			return store.ListAllTransactions(ctx, db, limit, offset)
		})
	if err != nil {
		return fmt.Errorf("admin cancel transaction: list transactions: %w", err)
	}

	h.Renderer.AppendOOB(w, "admin-transaction-list", AdminTransactionsPageData{
		User:         user,
		Transactions: transactions,
		Settings:     settings,
		CSRFToken:    middleware.CSRFTokenFromContext(ctx),
		ActivePage:   "admin-transactions",
		Page:         paging.Page,
		TotalPages:   paging.TotalPages,
	})

	return nil
}
