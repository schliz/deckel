package member

import (
	"fmt"
	"net/http"

	"github.com/schliz/deckel/internal/auth"
	"github.com/schliz/deckel/internal/handler"
	"github.com/schliz/deckel/internal/ledger"
	"github.com/schliz/deckel/internal/middleware"
	"github.com/schliz/deckel/internal/model"
	"github.com/schliz/deckel/internal/store"
)

// MenuPageData is the view model for the menu page.
type MenuPageData struct {
	User              *auth.RequestUser
	Categories        []handler.CategoryWithItems
	Settings          *model.Settings
	CSRFToken         string
	IsBlocked         bool
	ActivePage        string
	LowBalanceWarning bool
	// Favorites and Recent are the shortcut rows above the categories;
	// FavIDs marks favourite items for the star buttons.
	Favorites []model.Item
	Recent    []model.Item
	FavIDs    map[int64]bool
	// Notices lists bookings by others on the user's tab since the last "Gesehen".
	Notices []NoticeView
}

// MenuPage renders the drinks menu organized by category.
func (h *Handler) MenuPage(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	user := auth.UserFromContext(ctx)

	db := h.Store.DB()

	// Fetch settings.
	settings, err := store.GetSettings(ctx, db)
	if err != nil {
		return fmt.Errorf("menu: get settings: %w", err)
	}

	// Fetch categories.
	cats, err := store.ListCategories(ctx, db)
	if err != nil {
		return fmt.Errorf("menu: list categories: %w", err)
	}

	// Fetch items for each category.
	var categories []handler.CategoryWithItems
	for _, cat := range cats {
		items, err := store.ListItemsByCategory(ctx, db, cat.ID)
		if err != nil {
			return fmt.Errorf("menu: list items for category %d: %w", cat.ID, err)
		}
		if len(items) > 0 {
			categories = append(categories, handler.CategoryWithItems{
				Category: cat,
				Items:    items,
			})
		}
	}

	// Determine if user is blocked (at or below hard spending limit).
	isBlocked := user != nil && ledger.IsBlocked(settings, user.SpendingLimitDisabled, user.Balance)

	favorites, recent, favIDs, err := h.loadShortcuts(ctx, user.ID)
	if err != nil {
		return fmt.Errorf("menu: %w", err)
	}
	notices, err := h.loadNotices(ctx, user.ID)
	if err != nil {
		return fmt.Errorf("menu: %w", err)
	}

	data := MenuPageData{
		User:              user,
		Categories:        categories,
		Settings:          settings,
		CSRFToken:         middleware.CSRFTokenFromContext(ctx),
		IsBlocked:         isBlocked,
		ActivePage:        "menu",
		LowBalanceWarning: handler.IsLowBalance(user, settings),
		Favorites:         favorites,
		Recent:            recent,
		FavIDs:            favIDs,
		Notices:           notices,
	}

	h.Renderer.Page(w, r, "member/menu", data)
	return nil
}
