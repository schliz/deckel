package admin

// Admin user-state management: list view plus toggles for active / spending
// limit / barteamer flags, including the shared confirmation modal. Helpers
// for kiosk-target rejection and user-row rendering live here too because
// they are also reused by the deposit handlers in deposits.go.

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/schliz/deckel/internal/auth"
	"github.com/schliz/deckel/internal/handler"
	"github.com/schliz/deckel/internal/middleware"
	"github.com/schliz/deckel/internal/model"
	"github.com/schliz/deckel/internal/store"
)

// AdminUsersPageData is the view model for the admin user list page.
type AdminUsersPageData struct {
	User              *auth.RequestUser
	Users             []model.UserWithBalance
	Settings          *model.Settings
	CSRFToken         string
	ActivePage        string
	Page              int
	TotalPages        int
	LowBalanceWarning bool

	// Search/filter/sort state. Query is the URL-encoded state without the
	// page number, for building pagination links.
	Search  string
	Filter  string
	Sort    string
	Dir     string
	Query   string
	Filters []userFilterOption
	Cols    map[string]sortColumn
}

type userFilterOption struct{ Value, Label string }

// userFilterOptions lists the filters in display order.
var userFilterOptions = []userFilterOption{
	{store.UserFilterAll, "Alle"},
	{store.UserFilterActive, "Aktiv"},
	{store.UserFilterInactive, "Inaktiv"},
	{store.UserFilterBarteamer, "Barteamer"},
	{store.UserFilterNegative, "Im Minus"},
	{store.UserFilterWarning, "Unter Warnlimit"},
	{store.UserFilterKiosk, "Kiosk"},
}

// sortColumn is the view model of one sortable table header.
type sortColumn struct {
	Label   string
	URL     string // link that sorts by this column
	Active  bool   // currently sorted by this column
	Current string // current direction (asc/desc) when Active
	Right   bool
}

// userListParams are the whitelisted query parameters of the user list.
type userListParams struct {
	Search, Filter, Sort, Dir string
}

const maxSearchLen = 100

// parseUserListParams reads and whitelists q, filter, sort and dir.
func parseUserListParams(q url.Values) userListParams {
	search := strings.TrimSpace(q.Get("q"))
	if r := []rune(search); len(r) > maxSearchLen {
		search = string(r[:maxSearchLen])
	}
	sort, dir := store.NormalizeUserSort(q.Get("sort"), q.Get("dir"))
	return userListParams{
		Search: search,
		Filter: store.NormalizeUserFilter(q.Get("filter")),
		Sort:   sort,
		Dir:    dir,
	}
}

// values encodes the state; defaults are omitted to keep URLs short.
func (p userListParams) values() url.Values {
	v := url.Values{}
	if p.Search != "" {
		v.Set("q", p.Search)
	}
	if p.Filter != store.UserFilterAll {
		v.Set("filter", p.Filter)
	}
	if p.Sort != store.UserSortBalance || p.Dir != store.SortAsc {
		v.Set("sort", p.Sort)
		v.Set("dir", p.Dir)
	}
	return v
}

// sortColumns builds the header links: clicking the active column flips the
// direction, any other column starts ascending.
func (p userListParams) sortColumns() map[string]sortColumn {
	col := func(key, label string, right bool) sortColumn {
		next := store.SortAsc
		active := p.Sort == key
		if active && p.Dir == store.SortAsc {
			next = store.SortDesc
		}
		np := p
		np.Sort, np.Dir = key, next
		v := np.values()
		// Always spell out sort/dir so that the default column can be flipped.
		v.Set("sort", key)
		v.Set("dir", next)
		return sortColumn{Label: label, URL: "/admin/users?" + v.Encode(), Active: active, Current: p.Dir, Right: right}
	}
	return map[string]sortColumn{
		store.UserSortName:    col(store.UserSortName, "Name", false),
		store.UserSortBalance: col(store.UserSortBalance, "Guthaben", true),
		store.UserSortCreated: col(store.UserSortCreated, "Erstellt", false),
	}
}

// userRowData builds the template data map for a user-row fragment.
func userRowData(ub model.UserWithBalance, currentUserID int64) map[string]any {
	return map[string]any{
		"User":          ub,
		"CurrentUserID": currentUserID,
	}
}

// isFragmentRequest reports whether to answer with the partial only. HTMX
// history restores need the full page.
func isFragmentRequest(r *http.Request) bool {
	return handler.IsHTMX(r) && r.Header.Get("HX-History-Restore-Request") != "true"
}

// AdminUserList renders the paginated admin user list. Query parameters: q
// (search in name/email), filter, sort (name|balance|created), dir
// (asc|desc), page. Defaults to balance ascending.
func (h *Handler) AdminUserList(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	user := auth.UserFromContext(ctx)
	db := h.Store.DB()

	settings, err := store.GetSettings(ctx, db)
	if err != nil {
		return fmt.Errorf("admin user list: get settings: %w", err)
	}

	params := parseUserListParams(r.URL.Query())
	limit := settings.PaginationSize

	users, pg, err := handler.ListPage(limit, handler.PageParam(r), func(limit, offset int) ([]model.UserWithBalance, int, error) {
		return store.SearchUsersWithBalance(ctx, db, store.UserListQuery{
			Search:       params.Search,
			Filter:       params.Filter,
			Sort:         params.Sort,
			Dir:          params.Dir,
			WarningLimit: settings.WarningLimit,
			Limit:        limit,
			Offset:       offset,
		})
	})
	if err != nil {
		return fmt.Errorf("admin user list: list users: %w", err)
	}

	data := AdminUsersPageData{
		User:              user,
		Users:             users,
		Settings:          settings,
		CSRFToken:         middleware.CSRFTokenFromContext(ctx),
		ActivePage:        "admin-users",
		Page:              pg.Page,
		TotalPages:        pg.TotalPages,
		LowBalanceWarning: handler.IsLowBalance(user, settings),
		Search:            params.Search,
		Filter:            params.Filter,
		Sort:              params.Sort,
		Dir:               params.Dir,
		Query:             params.values().Encode(),
		Filters:           userFilterOptions,
		Cols:              params.sortColumns(),
	}

	if isFragmentRequest(r) {
		h.Renderer.Fragment(w, r, "user-list", data)
		return nil
	}

	h.Renderer.Page(w, r, "admin/users", data)
	return nil
}

// toggleSpec describes one boolean user flag toggle.
type toggleSpec struct {
	action      string // audit action
	rejectKiosk bool
	toggle      func(ctx context.Context, db store.DBTX, id int64) error
	value       func(ub *model.UserWithBalance) bool
	message     func(ub *model.UserWithBalance) string
}

// toggleUser runs a flag toggle and its audit event in one transaction and
// answers with the refreshed user row plus a toast.
func (h *Handler) toggleUser(w http.ResponseWriter, r *http.Request, spec toggleSpec) error {
	ctx := r.Context()
	reqUser := auth.UserFromContext(ctx)

	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		return &handler.ValidationError{Message: "ungültige Benutzer-ID"}
	}
	if spec.action == "user.toggle_active" && id == reqUser.ID {
		return &handler.ForbiddenError{Message: "Du kannst deinen eigenen Account nicht deaktivieren."}
	}

	var ub *model.UserWithBalance
	err = h.Store.WithTx(ctx, func(tx pgx.Tx) error {
		u, err := store.LockUser(ctx, tx, id)
		if err != nil {
			return err
		}
		if spec.rejectKiosk && u.IsKiosk {
			return &handler.ForbiddenError{Message: "Diese Aktion ist für Kiosk-Benutzer nicht verfügbar."}
		}
		if err := spec.toggle(ctx, tx, id); err != nil {
			return err
		}
		ub, err = store.GetUserWithBalance(ctx, tx, id)
		if err != nil {
			return err
		}
		return audit(ctx, tx, reqUser, spec.action, "user", id, map[string]any{
			"email":     ub.Email,
			"new_value": spec.value(ub),
		})
	})
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return &handler.NotFoundError{Message: "Benutzer nicht gefunden"}
		}
		return fmt.Errorf("%s: %w", spec.action, err)
	}

	handler.Trigger(w, handler.EventCloseModal)
	h.Renderer.Fragment(w, r, "user-row", userRowData(*ub, reqUser.ID))
	h.Renderer.AppendOOB(w, "toast", map[string]string{
		"Type":    "success",
		"Message": spec.message(ub),
	})
	return nil
}

// ToggleActive handles POST /admin/users/{id}/toggle-active.
func (h *Handler) ToggleActive(w http.ResponseWriter, r *http.Request) error {
	return h.toggleUser(w, r, toggleSpec{
		action:  "user.toggle_active",
		toggle:  store.ToggleActive,
		value:   func(ub *model.UserWithBalance) bool { return ub.IsActive },
		message: func(ub *model.UserWithBalance) string { return fmt.Sprintf("Status für %s geändert.", ub.FullName) },
	})
}

// ToggleSpendingLimit handles POST /admin/users/{id}/toggle-spending-limit.
func (h *Handler) ToggleSpendingLimit(w http.ResponseWriter, r *http.Request) error {
	return h.toggleUser(w, r, toggleSpec{
		action:      "user.toggle_spending_limit",
		rejectKiosk: true,
		toggle:      store.ToggleSpendingLimit,
		value:       func(ub *model.UserWithBalance) bool { return ub.SpendingLimitDisabled },
		message: func(ub *model.UserWithBalance) string {
			return fmt.Sprintf("Ausgabelimit für %s geändert.", ub.FullName)
		},
	})
}

// ToggleBarteamer handles POST /admin/users/{id}/toggle-barteamer.
func (h *Handler) ToggleBarteamer(w http.ResponseWriter, r *http.Request) error {
	return h.toggleUser(w, r, toggleSpec{
		action:      "user.toggle_barteamer",
		rejectKiosk: true,
		toggle:      store.ToggleBarteamer,
		value:       func(ub *model.UserWithBalance) bool { return ub.IsBarteamer },
		message:     func(ub *model.UserWithBalance) string { return fmt.Sprintf("Status für %s geändert.", ub.FullName) },
	})
}

// ConfirmToggleModal handles GET /admin/users/{id}/confirm-toggle?action=...
// and returns a confirmation modal fragment.
func (h *Handler) ConfirmToggleModal(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	reqUser := auth.UserFromContext(ctx)
	db := h.Store.DB()

	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		return &handler.ValidationError{Message: "ungültige Benutzer-ID"}
	}

	action := r.URL.Query().Get("action")

	ub, err := store.GetUserWithBalance(ctx, db, id)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return &handler.NotFoundError{Message: "Benutzer nicht gefunden"}
		}
		return fmt.Errorf("confirm toggle modal: get user: %w", err)
	}

	var title, message, postURL string
	isSelf := id == reqUser.ID

	// Block barteamer/spending-limit/deposit actions for kiosk users.
	if ub.IsKiosk && action != "active" {
		return &handler.ForbiddenError{Message: "Diese Aktion ist für Kiosk-Benutzer nicht verfügbar."}
	}

	switch action {
	case "active":
		postURL = fmt.Sprintf("/admin/users/%d/toggle-active", id)
		if ub.IsActive {
			title = "Benutzer deaktivieren"
			message = fmt.Sprintf("Möchtest du %s wirklich deaktivieren? Der Benutzer kann sich dann nicht mehr anmelden.", ub.FullName)
		} else {
			title = "Benutzer aktivieren"
			message = fmt.Sprintf("Möchtest du %s wieder aktivieren?", ub.FullName)
		}
		if isSelf {
			message = "Du kannst deinen eigenen Account nicht deaktivieren."
		}
	case "barteamer":
		postURL = fmt.Sprintf("/admin/users/%d/toggle-barteamer", id)
		if ub.IsBarteamer {
			title = "Auf Helfer setzen"
			message = fmt.Sprintf("Möchtest du %s auf Helfer-Preise umstellen?", ub.FullName)
		} else {
			title = "Auf Barteamer setzen"
			message = fmt.Sprintf("Möchtest du %s auf Barteamer-Preise umstellen?", ub.FullName)
		}
	case "spending-limit":
		postURL = fmt.Sprintf("/admin/users/%d/toggle-spending-limit", id)
		if ub.SpendingLimitDisabled {
			title = "Ausgabelimit aktivieren"
			message = fmt.Sprintf("Möchtest du das Ausgabelimit für %s wieder aktivieren?", ub.FullName)
		} else {
			title = "Ausgabelimit aufheben"
			message = fmt.Sprintf("Möchtest du das Ausgabelimit für %s aufheben?", ub.FullName)
		}
	default:
		return &handler.ValidationError{Message: "ungültige Aktion"}
	}

	data := map[string]any{
		"Title":     title,
		"Message":   message,
		"PostURL":   postURL,
		"UserID":    id,
		"IsSelf":    isSelf && action == "active",
		"CSRFToken": middleware.CSRFTokenFromContext(ctx),
	}

	h.Renderer.Fragment(w, r, "confirm-toggle-modal", data)
	return nil
}
