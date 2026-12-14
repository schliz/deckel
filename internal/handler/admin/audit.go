package admin

// Audit log viewer: newest events first, filterable by action.

import (
	"fmt"
	"math"
	"net/http"
	"net/url"
	"sort"
	"strings"

	"github.com/schliz/deckel/internal/auth"
	"github.com/schliz/deckel/internal/handler"
	"github.com/schliz/deckel/internal/middleware"
	"github.com/schliz/deckel/internal/model"
	"github.com/schliz/deckel/internal/money"
	"github.com/schliz/deckel/internal/store"
)

// auditActionLabels maps the known audit actions to German labels. It also
// defines the filter dropdown.
var auditActionLabels = map[string]string{
	"anonymization.run":          "Anonymisierung",
	"category.create":            "Kategorie angelegt",
	"category.delete":            "Kategorie gelöscht",
	"category.reorder":           "Kategorie verschoben",
	"category.update":            "Kategorie geändert",
	"deposits.bulk":              "Barabend-Einzahlungen",
	"item.create":                "Artikel angelegt",
	"item.delete":                "Artikel gelöscht",
	"item.reorder":               "Artikel verschoben",
	"item.update":                "Artikel geändert",
	"job.reminders":              "Erinnerungen (geplant)",
	"job.statements":             "Kontoauszüge (monatlich)",
	"menu_batch.apply":           "Karten-Import",
	"profile.json":               "Profil-Export (JSON)",
	"reminders.send_finished":    "Erinnerungen versendet",
	"reminders.send_started":     "Erinnerungsversand gestartet",
	"settings.update":            "Einstellungen geändert",
	"transaction.cancel":         "Buchung storniert",
	"transactions.csv":           "Transaktions-Export (CSV)",
	"user.delete":                "Nutzer gelöscht",
	"user.deposit":               "Einzahlung",
	"user.toggle_active":         "Aktiv-Status geändert",
	"user.toggle_barteamer":      "Barteamer-Status geändert",
	"user.toggle_spending_limit": "Ausgabelimit-Override geändert",
}

var auditTargetLabels = map[string]string{
	"user":        "Nutzer",
	"category":    "Kategorie",
	"item":        "Artikel",
	"transaction": "Transaktion",
	"settings":    "Einstellungen",
}

// auditActionLabel returns the German label, or the raw action if unknown.
func auditActionLabel(action string) string {
	if l, ok := auditActionLabels[action]; ok {
		return l
	}
	return action
}

type auditActionOption struct{ Value, Label string }

// auditActionOptions lists the known actions sorted by label.
func auditActionOptions() []auditActionOption {
	opts := make([]auditActionOption, 0, len(auditActionLabels))
	for v, l := range auditActionLabels {
		opts = append(opts, auditActionOption{v, l})
	}
	sort.Slice(opts, func(i, j int) bool { return opts[i].Label < opts[j].Label })
	return opts
}

type auditDetail struct{ Key, Value string }

type auditRow struct {
	Event       store.AuditEvent
	ActionLabel string
	Target      string
	Details     []auditDetail
}

// formatAuditValue renders one JSON detail value as text. Keys ending in
// _cents are shown as euros.
func formatAuditValue(key string, v any) string {
	switch x := v.(type) {
	case nil:
		return "–"
	case bool:
		if x {
			return "ja"
		}
		return "nein"
	case float64: // all JSON numbers
		if x == math.Trunc(x) && math.Abs(x) < 1e15 {
			if strings.HasSuffix(key, "_cents") {
				return money.Format(int64(x))
			}
			return fmt.Sprintf("%d", int64(x))
		}
		return fmt.Sprintf("%g", x)
	case string:
		return x
	case []any:
		parts := make([]string, len(x))
		for i, e := range x {
			parts[i] = formatAuditValue(key, e)
		}
		return strings.Join(parts, ", ")
	default:
		return fmt.Sprintf("%v", x)
	}
}

// auditDetails renders the details map as sorted key/value pairs.
func auditDetails(d map[string]any) []auditDetail {
	keys := make([]string, 0, len(d))
	for k := range d {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := make([]auditDetail, len(keys))
	for i, k := range keys {
		out[i] = auditDetail{Key: k, Value: formatAuditValue(k, d[k])}
	}
	return out
}

func auditTarget(e store.AuditEvent) string {
	if e.TargetType == "" {
		return "–"
	}
	label := e.TargetType
	if l, ok := auditTargetLabels[e.TargetType]; ok {
		label = l
	}
	if e.TargetID != nil {
		return fmt.Sprintf("%s #%d", label, *e.TargetID)
	}
	return label
}

// AuditPageData is the view model of the audit log page.
type AuditPageData struct {
	User              *auth.RequestUser
	Settings          *model.Settings
	CSRFToken         string
	ActivePage        string
	LowBalanceWarning bool
	Rows              []auditRow
	Actions           []auditActionOption
	Action            string
	Query             string
	Page              int
	TotalPages        int
	Total             int
}

// AuditLog handles GET /admin/audit?action=&page=.
func (h *Handler) AuditLog(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	user := auth.UserFromContext(ctx)
	db := h.Store.DB()

	settings, err := store.GetSettings(ctx, db)
	if err != nil {
		return fmt.Errorf("audit log: get settings: %w", err)
	}

	action := r.URL.Query().Get("action")
	if _, ok := auditActionLabels[action]; !ok {
		action = "" // whitelist: unknown filter values mean "all"
	}

	var total int
	events, pg, err := handler.ListPage(settings.PaginationSize, handler.PageParam(r), func(limit, offset int) ([]store.AuditEvent, int, error) {
		ev, n, err := store.ListAuditEventsByAction(ctx, db, action, limit, offset)
		total = n
		return ev, n, err
	})
	if err != nil {
		return fmt.Errorf("audit log: %w", err)
	}

	rows := make([]auditRow, len(events))
	for i, e := range events {
		rows[i] = auditRow{Event: e, ActionLabel: auditActionLabel(e.Action), Target: auditTarget(e), Details: auditDetails(e.Details)}
	}

	query := ""
	if action != "" {
		query = url.Values{"action": {action}}.Encode()
	}
	data := AuditPageData{
		User:              user,
		Settings:          settings,
		CSRFToken:         middleware.CSRFTokenFromContext(ctx),
		ActivePage:        "admin-audit",
		LowBalanceWarning: handler.IsLowBalance(user, settings),
		Rows:              rows,
		Actions:           auditActionOptions(),
		Action:            action,
		Query:             query,
		Page:              pg.Page,
		TotalPages:        pg.TotalPages,
		Total:             total,
	}
	if isFragmentRequest(r) {
		h.Renderer.Fragment(w, r, "audit-list", data)
		return nil
	}
	h.Renderer.Page(w, r, "admin/audit", data)
	return nil
}
