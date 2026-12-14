package admin

import (
	"crypto/rand"
	"encoding/csv"
	"encoding/json"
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

// MenuBatchSession holds the parsed diff between upload and apply. It is
// persisted as JSON in menu_batch_sessions (30 minutes, one use).
type MenuBatchSession struct {
	Changes  []ItemChange
	Warnings []string
}

// ItemChange describes a single item's old vs new values.
type ItemChange struct {
	ItemID                int64
	CategoryName          string
	OldName               string
	NewName               string
	NameChanged           bool
	OldPriceBarteamer     int64
	NewPriceBarteamer     int64
	PriceBarteamerChanged bool
	OldPriceHelfer        int64
	NewPriceHelfer        int64
	PriceHelferChanged    bool
}

// MenuBatchPageData is the view model for the menu batch edit page.
type MenuBatchPageData struct {
	User              *auth.RequestUser
	Categories        []model.Category
	Settings          *model.Settings
	CSRFToken         string
	ActivePage        string
	LowBalanceWarning bool
}

// MenuBatchDiffData is the view model for the diff preview fragment.
type MenuBatchDiffData struct {
	SessionToken string
	Changes      []ItemChange
	Warnings     []string
	CSRFToken    string
}

// MenuBatchResultData is the view model for the apply result fragment.
type MenuBatchResultData struct {
	Success      bool
	UpdatedCount int
	ErrorMessage string
}

// MenuBatchPage renders the menu batch edit wizard page.
func (h *Handler) MenuBatchPage(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	user := auth.UserFromContext(ctx)
	db := h.Store.DB()

	settings, err := store.GetSettings(ctx, db)
	if err != nil {
		return fmt.Errorf("menu batch: get settings: %w", err)
	}

	cats, err := store.ListCategories(ctx, db)
	if err != nil {
		return fmt.Errorf("menu batch: list categories: %w", err)
	}

	data := MenuBatchPageData{
		User:              user,
		Categories:        cats,
		Settings:          settings,
		CSRFToken:         middleware.CSRFTokenFromContext(ctx),
		ActivePage:        "admin-menu",
		LowBalanceWarning: handler.IsLowBalance(user, settings),
	}

	h.Renderer.Page(w, r, "admin/menu_batch", data)
	return nil
}

// MenuBatchExport exports menu items as a semicolon-separated CSV file.
func (h *Handler) MenuBatchExport(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	db := h.Store.DB()

	categoryFilter := r.URL.Query().Get("category")

	cats, err := store.ListCategories(ctx, db)
	if err != nil {
		return fmt.Errorf("menu batch export: list categories: %w", err)
	}

	// Build a map of category ID → name.
	catMap := make(map[int64]string, len(cats))
	for _, c := range cats {
		catMap[c.ID] = c.Name
	}

	// Collect items based on filter.
	var items []model.Item
	if categoryFilter == "" || categoryFilter == "all" {
		for _, c := range cats {
			catItems, err := store.ListItemsByCategory(ctx, db, c.ID)
			if err != nil {
				return fmt.Errorf("menu batch export: list items for category %d: %w", c.ID, err)
			}
			items = append(items, catItems...)
		}
	} else {
		catID, err := strconv.ParseInt(categoryFilter, 10, 64)
		if err != nil {
			return &handler.ValidationError{Message: "Ungültige Kategorie-ID"}
		}
		items, err = store.ListItemsByCategory(ctx, db, catID)
		if err != nil {
			return fmt.Errorf("menu batch export: list items: %w", err)
		}
	}

	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename=getraenkekarte.csv`)

	// Write UTF-8 BOM for Excel compatibility.
	w.Write([]byte{0xEF, 0xBB, 0xBF})

	cw := csv.NewWriter(w)
	cw.Comma = ';'

	// Header row.
	cw.Write([]string{"id", "kategorie", "name", "preis_barteamer", "preis_helfer"})

	for _, item := range items {
		catName := catMap[item.CategoryID]
		cw.Write([]string{
			strconv.FormatInt(item.ID, 10),
			catName,
			item.Name,
			money.FormatPlain(item.PriceBarteamer),
			money.FormatPlain(item.PriceHelfer),
		})
	}

	cw.Flush()
	return cw.Error()
}

// MenuBatchUpload parses an uploaded CSV, computes a diff, and shows a preview.
func (h *Handler) MenuBatchUpload(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	db := h.Store.DB()

	user := auth.UserFromContext(ctx)

	if err := r.ParseMultipartForm(1 << 20); err != nil {
		return &handler.ValidationError{Message: "Datei zu groß (max. 1 MB)"}
	}

	file, _, err := r.FormFile("file")
	if err != nil {
		return &handler.ValidationError{Message: "Keine Datei ausgewählt"}
	}
	defer file.Close()

	cr := csv.NewReader(file)
	cr.Comma = ';'
	cr.LazyQuotes = true

	records, err := cr.ReadAll()
	if err != nil {
		return &handler.ValidationError{Message: "CSV konnte nicht gelesen werden: " + err.Error()}
	}

	if len(records) < 2 {
		return &handler.ValidationError{Message: "CSV-Datei ist leer oder enthält nur die Kopfzeile"}
	}

	// Validate header.
	header := records[0]
	if len(header) < 5 {
		return &handler.ValidationError{Message: "CSV-Kopfzeile muss mindestens 5 Spalten haben (id;kategorie;name;preis_barteamer;preis_helfer)"}
	}

	// Build category name map for display.
	cats, err := store.ListCategories(ctx, db)
	if err != nil {
		return fmt.Errorf("menu batch upload: list categories: %w", err)
	}
	catMap := make(map[int64]string, len(cats))
	for _, c := range cats {
		catMap[c.ID] = c.Name
	}

	var changes []ItemChange
	var warnings []string

	for i, row := range records[1:] {
		lineNum := i + 2 // 1-based, skip header

		if len(row) < 5 {
			warnings = append(warnings, fmt.Sprintf("Zeile %d: Zu wenige Spalten, übersprungen", lineNum))
			continue
		}

		// Strip BOM from first field if present.
		idStr := strings.TrimPrefix(strings.TrimSpace(row[0]), "\xEF\xBB\xBF")
		itemID, err := strconv.ParseInt(idStr, 10, 64)
		if err != nil {
			warnings = append(warnings, fmt.Sprintf("Zeile %d: Ungültige ID '%s'", lineNum, idStr))
			continue
		}

		name := strings.TrimSpace(row[2])
		if name == "" {
			warnings = append(warnings, fmt.Sprintf("Zeile %d: Name darf nicht leer sein", lineNum))
			continue
		}

		priceBarteamer, warn := parseMenuBatchPrice(row[3])
		if warn != "" {
			warnings = append(warnings, fmt.Sprintf("Zeile %d: %s", lineNum, warn))
			continue
		}
		priceHelfer, warn := parseMenuBatchPrice(row[4])
		if warn != "" {
			warnings = append(warnings, fmt.Sprintf("Zeile %d: %s", lineNum, warn))
			continue
		}

		// Look up existing item.
		item, err := store.GetItem(ctx, db, itemID)
		if err != nil {
			if errors.Is(err, store.ErrNotFound) {
				warnings = append(warnings, fmt.Sprintf("Zeile %d: Unbekannte ID %d", lineNum, itemID))
				continue
			}
			return fmt.Errorf("menu batch upload: get item %d: %w", itemID, err)
		}

		if item.DeletedAt != nil {
			warnings = append(warnings, fmt.Sprintf("Zeile %d: Artikel wurde gelöscht (ID %d)", lineNum, itemID))
			continue
		}

		// Compute diff.
		change := ItemChange{
			ItemID:                itemID,
			CategoryName:          catMap[item.CategoryID],
			OldName:               item.Name,
			NewName:               name,
			NameChanged:           item.Name != name,
			OldPriceBarteamer:     item.PriceBarteamer,
			NewPriceBarteamer:     priceBarteamer,
			PriceBarteamerChanged: item.PriceBarteamer != priceBarteamer,
			OldPriceHelfer:        item.PriceHelfer,
			NewPriceHelfer:        priceHelfer,
			PriceHelferChanged:    item.PriceHelfer != priceHelfer,
		}

		if change.NameChanged || change.PriceBarteamerChanged || change.PriceHelferChanged {
			changes = append(changes, change)
		}
	}

	// Generate session token.
	tokenBytes := make([]byte, 32)
	if _, err := rand.Read(tokenBytes); err != nil {
		return fmt.Errorf("menu batch upload: generate token: %w", err)
	}
	token := fmt.Sprintf("%x", tokenBytes)

	payload, err := json.Marshal(MenuBatchSession{Changes: changes, Warnings: warnings})
	if err != nil {
		return fmt.Errorf("menu batch upload: encode session: %w", err)
	}
	if err := store.SaveMenuBatchSession(ctx, db, token, user.ID, payload); err != nil {
		return fmt.Errorf("menu batch upload: %w", err)
	}

	data := MenuBatchDiffData{
		SessionToken: token,
		Changes:      changes,
		Warnings:     warnings,
		CSRFToken:    middleware.CSRFTokenFromContext(ctx),
	}

	h.Renderer.Fragment(w, r, "menu-batch-diff-preview", data)
	return nil
}

// batchApplyError is an apply failure whose message is meant for the admin.
type batchApplyError struct{ msg string }

func (e *batchApplyError) Error() string { return e.msg }

// MenuBatchApply applies the changes from a menu batch upload session. The
// session is consumed inside the same transaction as the updates, so a failed
// apply leaves it available.
func (h *Handler) MenuBatchApply(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	user := auth.UserFromContext(ctx)

	token := r.FormValue("session_token")

	var updatedCount int
	err := h.Store.WithTx(ctx, func(tx pgx.Tx) error {
		payload, err := store.TakeMenuBatchSession(ctx, tx, token, user.ID)
		if err != nil {
			return err
		}
		var session MenuBatchSession
		if err := json.Unmarshal(payload, &session); err != nil {
			return fmt.Errorf("decode menu batch session: %w", err)
		}
		if len(session.Changes) == 0 {
			return nil
		}

		for _, change := range session.Changes {
			// Verify item still exists and is not deleted.
			item, err := store.GetItem(ctx, tx, change.ItemID)
			if err != nil {
				if errors.Is(err, store.ErrNotFound) {
					return &batchApplyError{fmt.Sprintf("Artikel ID %d nicht mehr gefunden", change.ItemID)}
				}
				return err
			}
			if item.DeletedAt != nil {
				return &batchApplyError{fmt.Sprintf("Artikel '%s' (ID %d) wurde zwischenzeitlich gelöscht", item.Name, change.ItemID)}
			}
			if err := store.UpdateItem(ctx, tx, change.ItemID, change.NewName, change.NewPriceBarteamer, change.NewPriceHelfer); err != nil {
				return fmt.Errorf("update item %d: %w", change.ItemID, err)
			}
			updatedCount++
		}
		return audit(ctx, tx, user, "menu_batch.apply", "", 0, map[string]any{
			"updated": updatedCount,
			"items":   batchAuditItems(session.Changes),
		})
	})
	if err != nil {
		var be *batchApplyError
		switch {
		case errors.Is(err, store.ErrNotFound):
			return &handler.ValidationError{Message: "Sitzung abgelaufen. Bitte erneut hochladen."}
		case errors.As(err, &be):
			h.Renderer.Fragment(w, r, "menu-batch-apply-result", MenuBatchResultData{ErrorMessage: be.msg})
			return nil
		}
		return fmt.Errorf("menu batch apply: %w", err)
	}

	h.Renderer.Fragment(w, r, "menu-batch-apply-result", MenuBatchResultData{Success: true, UpdatedCount: updatedCount})
	return nil
}

// batchAuditItems summarizes the changed items for the audit log.
func batchAuditItems(changes []ItemChange) []map[string]any {
	out := make([]map[string]any, 0, len(changes))
	for _, c := range changes {
		out = append(out, map[string]any{
			"id":                    c.ItemID,
			"old_name":              c.OldName,
			"new_name":              c.NewName,
			"price_barteamer_cents": c.NewPriceBarteamer,
			"price_helfer_cents":    c.NewPriceHelfer,
		})
	}
	return out
}

// parseMenuBatchPrice parses a German-locale price cell like "1,50" into cents.
// On failure it returns a warning text for the preview.
func parseMenuBatchPrice(s string) (int64, string) {
	s = strings.TrimSpace(s)
	cents, err := money.ParseEuro(s, ledger.MaxPriceCents)
	switch {
	case errors.Is(err, money.ErrAmbiguous), errors.Is(err, money.ErrTooLarge):
		return 0, fmt.Sprintf("Ungültiger Preis '%s' (%s)", s, err.Error())
	case err != nil:
		return 0, fmt.Sprintf("Ungültiger Preis '%s'", s)
	case cents <= 0:
		return 0, "Preis muss größer als 0 sein"
	}
	return cents, ""
}
