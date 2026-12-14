package member

// Favourites and "Zuletzt bestellt" shortcut rows on the member menu.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/schliz/deckel/internal/auth"
	"github.com/schliz/deckel/internal/handler"
	"github.com/schliz/deckel/internal/ledger"
	"github.com/schliz/deckel/internal/model"
	"github.com/schliz/deckel/internal/store"
)

const (
	// EventFavoritesChanged is emitted with {item, favorite} after a star toggle.
	EventFavoritesChanged = "deckel:favoritesChanged"

	recentItemsLimit = 5
	recentItemsDays  = 60
)

// loadShortcuts returns the favourite and recently ordered items of a user and
// the set of favourite item IDs. Soft-deleted items never appear.
func (h *Handler) loadShortcuts(ctx context.Context, userID int64) (favorites, recent []model.Item, favIDs map[int64]bool, err error) {
	db := h.Store.DB()
	favorites, err = store.ListFavoriteItems(ctx, db, userID)
	if err != nil {
		return nil, nil, nil, err
	}
	since := time.Now().AddDate(0, 0, -recentItemsDays)
	recent, err = store.ListRecentItems(ctx, db, userID, since, recentItemsLimit)
	if err != nil {
		return nil, nil, nil, err
	}
	favIDs = make(map[int64]bool, len(favorites))
	for _, it := range favorites {
		favIDs[it.ID] = true
	}
	return favorites, recent, favIDs, nil
}

// ToggleFavorite flips the favourite star of an item and returns the updated
// star button.
func (h *Handler) ToggleFavorite(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	user := auth.UserFromContext(ctx)
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		return &handler.NotFoundError{Message: "Artikel nicht gefunden"}
	}
	fav, err := store.ToggleFavorite(ctx, h.Store.DB(), user.ID, id)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return &handler.NotFoundError{Message: "Artikel nicht gefunden"}
		}
		return fmt.Errorf("toggle favorite: %w", err)
	}
	item, err := store.GetItem(ctx, h.Store.DB(), id)
	if err != nil {
		return fmt.Errorf("toggle favorite: get item: %w", err)
	}
	detail, _ := json.Marshal(map[string]any{EventFavoritesChanged: map[string]any{"item": id, "favorite": fav}})
	w.Header().Set("HX-Trigger", string(detail))
	h.Renderer.Fragment(w, r, "favorite-button", map[string]any{"ItemID": id, "Name": item.Name, "Fav": fav})
	return nil
}

// FavoritesRow re-renders the "Favoriten" section after a star toggle.
func (h *Handler) FavoritesRow(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	user := auth.UserFromContext(ctx)
	settings, err := store.GetSettings(ctx, h.Store.DB())
	if err != nil {
		return fmt.Errorf("favorites row: get settings: %w", err)
	}
	favorites, err := store.ListFavoriteItems(ctx, h.Store.DB(), user.ID)
	if err != nil {
		return fmt.Errorf("favorites row: %w", err)
	}
	h.Renderer.Fragment(w, r, "menu-favorites", MenuPageData{
		User:      user,
		Favorites: favorites,
		IsBlocked: ledger.IsBlocked(settings, user.SpendingLimitDisabled, user.Balance),
	})
	return nil
}
