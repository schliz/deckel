package member

import (
	"archive/zip"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"time"

	"github.com/schliz/deckel/internal/auth"
	"github.com/schliz/deckel/internal/handler"
	"github.com/schliz/deckel/internal/middleware"
	"github.com/schliz/deckel/internal/model"
	"github.com/schliz/deckel/internal/money"
	"github.com/schliz/deckel/internal/store"
)

// ProfilePageData is the view model for the profile page.
type ProfilePageData struct {
	User              *auth.RequestUser
	CSRFToken         string
	ActivePage        string
	LowBalanceWarning bool
	Statement         *StatementData
	KioskPin          KioskPinData
}

// ProfilePage renders the user profile page.
func (h *Handler) ProfilePage(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	user := auth.UserFromContext(ctx)

	settings, err := store.GetSettings(ctx, h.Store.DB())
	if err != nil {
		return fmt.Errorf("profile: get settings: %w", err)
	}

	hasPin, err := store.HasKioskPin(ctx, h.Store.DB(), user.ID)
	if err != nil {
		return fmt.Errorf("profile: kiosk pin: %w", err)
	}
	statement, _, _, err := h.buildStatement(r, time.Now().Format("2006-01"))
	if err != nil {
		return fmt.Errorf("profile: statement: %w", err)
	}

	data := ProfilePageData{
		User:              user,
		CSRFToken:         middleware.CSRFTokenFromContext(ctx),
		ActivePage:        "profile",
		LowBalanceWarning: handler.IsLowBalance(user, settings),
		Statement:         statement,
		KioskPin:          KioskPinData{HasPin: hasPin, CSRFToken: middleware.CSRFTokenFromContext(ctx)},
	}

	h.Renderer.Page(w, r, "member/profile", data)
	return nil
}

// ExportData generates a GDPR data export as a ZIP file containing profile.json and transactions.csv.
func (h *Handler) ExportData(w http.ResponseWriter, r *http.Request) error {
	user := auth.UserFromContext(r.Context())
	ctx := r.Context()

	// Fetch all transactions for this user.
	txns, err := store.ListAllTransactionsByUser(ctx, h.Store.DB(), user.ID)
	if err != nil {
		return fmt.Errorf("export data: list transactions: %w", err)
	}

	// Build profile JSON.
	profile := map[string]any{
		"email":        user.Email,
		"full_name":    user.FullName,
		"given_name":   user.GivenName,
		"family_name":  user.FamilyName,
		"is_barteamer": user.IsBarteamer,
		"is_admin":     user.IsAdmin,
		"is_active":    user.IsActive,
		"balance":      user.Balance,
		"created_at":   user.CreatedAt,
	}
	profileJSON, err := json.MarshalIndent(profile, "", "  ")
	if err != nil {
		return fmt.Errorf("export data: marshal profile: %w", err)
	}

	// Write ZIP response.
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", `attachment; filename=deckel-export.zip`)

	zw := zip.NewWriter(w)

	// Add profile.json.
	pw, err := zw.Create("profile.json")
	if err != nil {
		return fmt.Errorf("export data: create profile.json: %w", err)
	}
	if _, err := pw.Write(profileJSON); err != nil {
		return fmt.Errorf("export data: write profile.json: %w", err)
	}

	// Add transactions.csv (semicolon separator, German locale).
	tw, err := zw.Create("transactions.csv")
	if err != nil {
		return fmt.Errorf("export data: create transactions.csv: %w", err)
	}
	if err := writeTransactionsCSV(tw, txns); err != nil {
		return fmt.Errorf("export data: write transactions.csv: %w", err)
	}

	if err := zw.Close(); err != nil {
		return fmt.Errorf("export data: close zip: %w", err)
	}

	return nil
}

// writeTransactionsCSV writes the transaction export as CSV with ';' as
// separator. Amounts are plain German decimals ("-1,50").
func writeTransactionsCSV(w io.Writer, txns []model.Transaction) error {
	cw := csv.NewWriter(w)
	cw.Comma = ';'

	if err := cw.Write([]string{"Datum", "Beschreibung", "Menge", "Betrag", "Typ", "Status"}); err != nil {
		return err
	}
	for _, t := range txns {
		beschreibung := ""
		if t.Description != nil {
			beschreibung = *t.Description
		} else if t.ItemTitle != nil {
			beschreibung = *t.ItemTitle
		}

		menge := ""
		if t.Quantity != nil {
			menge = strconv.Itoa(*t.Quantity)
		}

		status := "Aktiv"
		if t.CancelledAt != nil {
			status = "Storniert"
		}

		if err := cw.Write([]string{
			t.CreatedAt.Format("02.01.2006 15:04"),
			csvText(beschreibung),
			menge,
			money.FormatPlain(t.Amount),
			csvText(t.Type),
			status,
		}); err != nil {
			return err
		}
	}
	cw.Flush()
	return cw.Error()
}

// csvText neutralizes spreadsheet formula injection: text cells starting with
// = + - @ tab or CR get a leading apostrophe so Excel/LibreOffice treat them
// as text.
func csvText(s string) string {
	if s == "" {
		return s
	}
	switch s[0] {
	case '=', '+', '-', '@', '\t', '\r':
		return "'" + s
	}
	return s
}
