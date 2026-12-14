package admin

// "Barabend" bulk deposits: one page lists all active members with an amount
// input each; submitting books every non-empty row through ledger.Deposit.
// Each row carries its own idempotency key generated at render time, so
// resubmitting the same form never books a row twice.

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"sort"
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

const (
	bulkAmountPrefix = "amount_"
	bulkKeyPrefix    = "key_"
	bulkDefaultNote  = "Einzahlung (Barabend)"
)

// bulkRow is one table row of the Barabend page.
type bulkRow struct {
	User model.UserWithBalance
	Key  string
}

// BulkDepositsPageData is the view model of the Barabend page.
type BulkDepositsPageData struct {
	User              *auth.RequestUser
	Settings          *model.Settings
	CSRFToken         string
	ActivePage        string
	LowBalanceWarning bool
	Rows              []bulkRow
	DefaultNote       string
}

// BulkDepositsPage handles GET /admin/deposits.
func (h *Handler) BulkDepositsPage(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	user := auth.UserFromContext(ctx)
	db := h.Store.DB()

	settings, err := store.GetSettings(ctx, db)
	if err != nil {
		return fmt.Errorf("bulk deposits: get settings: %w", err)
	}
	users, err := store.ListActiveUsersWithBalance(ctx, db)
	if err != nil {
		return fmt.Errorf("bulk deposits: list users: %w", err)
	}
	rows := make([]bulkRow, len(users))
	for i, u := range users {
		rows[i] = bulkRow{User: u, Key: ledger.NewKey()}
	}

	h.Renderer.Page(w, r, "admin/deposits", BulkDepositsPageData{
		User:              user,
		Settings:          settings,
		CSRFToken:         middleware.CSRFTokenFromContext(ctx),
		ActivePage:        "admin-deposits",
		LowBalanceWarning: handler.IsLowBalance(user, settings),
		Rows:              rows,
		DefaultNote:       bulkDefaultNote,
	})
	return nil
}

// bulkEntry is one parsed, validated deposit row.
type bulkEntry struct {
	UserID int64
	Cents  int64
	Key    string
}

// parseBulkDeposits extracts the rows with a non-empty amount from form. It
// validates every amount and every user (must be in names, i.e. an active
// non-kiosk user) before anything is booked, and reports all problems at once
// as "name (reason)" strings in bad.
func parseBulkDeposits(form map[string][]string, names map[int64]string) (entries []bulkEntry, bad []string) {
	first := func(k string) string {
		if v := form[k]; len(v) > 0 {
			return strings.TrimSpace(v[0])
		}
		return ""
	}
	var ids []int64
	for k := range form {
		if !strings.HasPrefix(k, bulkAmountPrefix) || first(k) == "" {
			continue
		}
		id, err := strconv.ParseInt(strings.TrimPrefix(k, bulkAmountPrefix), 10, 64)
		if err != nil {
			bad = append(bad, "Zeile "+strings.TrimPrefix(k, bulkAmountPrefix)+" (ungültige Nutzer-ID)")
			continue
		}
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })

	for _, id := range ids {
		raw := first(bulkAmountPrefix + strconv.FormatInt(id, 10))
		name, ok := names[id]
		if !ok {
			bad = append(bad, fmt.Sprintf("Nutzer %d (nicht gefunden oder nicht aktiv)", id))
			continue
		}
		cents, err := money.ParseEuro(raw, ledger.MaxDepositCents)
		if err == nil && cents <= 0 {
			err = money.ErrInvalid
		}
		if err != nil {
			bad = append(bad, fmt.Sprintf("%s (%s)", name, err.Error()))
			continue
		}
		key := ledger.NormalizeKey(first(bulkKeyPrefix + strconv.FormatInt(id, 10)))
		if key == "" {
			bad = append(bad, fmt.Sprintf("%s (Formular veraltet)", name))
			continue
		}
		entries = append(entries, bulkEntry{UserID: id, Cents: cents, Key: key})
	}
	return entries, bad
}

// summarizeBad joins at most 10 problem rows for an error message.
func summarizeBad(bad []string) string {
	const maxShown = 10
	shown := bad
	rest := 0
	if len(bad) > maxShown {
		shown, rest = bad[:maxShown], len(bad)-maxShown
	}
	msg := strings.Join(shown, "; ")
	if rest > 0 {
		msg += fmt.Sprintf("; und %d weitere", rest)
	}
	return msg
}

// bulkFailure is a row that could not be booked.
type bulkFailure struct {
	Name   string
	Reason string
}

// bulkResult is the outcome shown after submitting.
type bulkResult struct {
	Count      int // newly booked
	Replayed   int // already booked by an earlier submission with the same key
	TotalCents int64
	Failures   []bulkFailure
}

// BulkDeposits handles POST /admin/deposits.
func (h *Handler) BulkDeposits(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	reqUser := auth.UserFromContext(ctx)
	db := h.Store.DB()

	if err := r.ParseForm(); err != nil {
		return &handler.ValidationError{Message: "Ungültige Formulardaten"}
	}
	note := strings.TrimSpace(r.PostFormValue("note"))
	if note == "" {
		note = bulkDefaultNote
	}
	if err := handler.ValidateTextLen(note, 500, "Notiz"); err != nil {
		return err
	}

	users, err := store.ListActiveUsersWithBalance(ctx, db)
	if err != nil {
		return fmt.Errorf("bulk deposits: list users: %w", err)
	}
	names := make(map[int64]string, len(users))
	for _, u := range users {
		names[u.ID] = u.FullName
	}

	entries, bad := parseBulkDeposits(r.PostForm, names)
	if len(bad) > 0 {
		return &handler.ValidationError{Message: "Nichts gebucht. Ungültige Zeilen: " + summarizeBad(bad)}
	}
	if len(entries) == 0 {
		return &handler.ValidationError{Message: "Keine Beträge eingegeben"}
	}

	res := h.bookBulk(ctx, reqUser, entries, note, names)

	if res.Count > 0 || len(res.Failures) > 0 {
		if err := audit(ctx, db, reqUser, "deposits.bulk", "", 0, map[string]any{
			"count":       res.Count,
			"total_cents": res.TotalCents,
			"replayed":    res.Replayed,
			"failed":      len(res.Failures),
			"note":        note,
		}); err != nil {
			return fmt.Errorf("bulk deposits: audit: %w", err)
		}
	}

	toastType, toastMsg := "success", fmt.Sprintf("%d Einzahlungen gebucht (%s)", res.Count, money.Format(res.TotalCents))
	switch {
	case len(res.Failures) > 0:
		toastType = "warning"
		toastMsg = fmt.Sprintf("%d gebucht, %d fehlgeschlagen", res.Count, len(res.Failures))
	case res.Count == 0 && res.Replayed > 0:
		toastType, toastMsg = "info", "Bereits gebucht – nichts doppelt gebucht"
	}

	handler.Trigger(w, handler.EventBalanceChanged)
	h.Renderer.Fragment(w, r, "bulk-deposit-result", res)
	h.Renderer.AppendOOB(w, "toast", map[string]string{"Type": toastType, "Message": toastMsg})
	return nil
}

// bookBulk books every entry through ledger.Deposit, each in its own
// transaction with its own idempotency key. A failing row does not stop the
// others; replayed rows (same key as an earlier submission) are counted
// separately and booked nothing.
func (h *Handler) bookBulk(ctx context.Context, reqUser *auth.RequestUser, entries []bulkEntry, note string, names map[int64]string) bulkResult {
	var res bulkResult
	for _, e := range entries {
		e := e
		booking, err := h.Ledger().Deposit(ctx, ledger.DepositInput{
			Actor:        handler.ActorFrom(reqUser),
			TargetUserID: e.UserID,
			Cents:        e.Cents,
			Note:         note,
			Key:          e.Key,
			Hook: func(ctx context.Context, tx pgx.Tx, txn *model.Transaction) error {
				return audit(ctx, tx, reqUser, "user.deposit", "user", e.UserID, map[string]any{
					"amount_cents":   e.Cents,
					"transaction_id": txn.ID,
					"bulk":           true,
				})
			},
		})
		if err != nil {
			res.Failures = append(res.Failures, bulkFailure{Name: names[e.UserID], Reason: bulkReason(err)})
			continue
		}
		if booking.Replayed {
			res.Replayed++
			continue
		}
		res.Count++
		res.TotalCents += e.Cents
	}

	return res
}

// bulkReason extracts a user-facing reason from a booking error.
func bulkReason(err error) string {
	var le *ledger.Error
	if errors.As(err, &le) {
		return le.Msg
	}
	return "Interner Fehler"
}
