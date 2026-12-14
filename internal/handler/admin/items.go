package admin

// Admin menu management: item-level handlers (create, edit, reorder, soft
// delete). Each mutation re-renders the category list via the helper in
// categories.go.

import (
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

// parsePrice parses a price field; it must be a valid amount greater than 0.
func parsePrice(s, label string) (int64, error) {
	cents, err := money.ParseEuro(s, ledger.MaxPriceCents)
	switch {
	case errors.Is(err, money.ErrAmbiguous), errors.Is(err, money.ErrTooLarge):
		return 0, &handler.ValidationError{Message: label + ": " + err.Error()}
	case err != nil || cents <= 0:
		return 0, &handler.ValidationError{Message: label + " muss größer als 0 sein"}
	}
	return cents, nil
}

// CreateItem handles POST /admin/categories/{cat_id}/items to add a new drink item.
func (h *Handler) CreateItem(w http.ResponseWriter, r *http.Request) error {
	catIDStr := r.PathValue("id")
	catID, err := strconv.ParseInt(catIDStr, 10, 64)
	if err != nil {
		return &handler.NotFoundError{Message: "Kategorie nicht gefunden"}
	}

	name := strings.TrimSpace(r.FormValue("name"))
	if name == "" {
		return &handler.ValidationError{Message: "Artikelname darf nicht leer sein"}
	}

	if err := handler.ValidateTextLen(name, 255, "Artikelname"); err != nil {
		return err
	}

	priceBarteamer, err := parsePrice(r.FormValue("price_barteamer"), "Barteamer-Preis")
	if err != nil {
		return err
	}
	priceHelfer, err := parsePrice(r.FormValue("price_helfer"), "Helfer-Preis")
	if err != nil {
		return err
	}

	ctx := r.Context()
	user := auth.UserFromContext(ctx)

	err = h.mutate(ctx, user, "item.create", "item", map[string]any{
		"name": name, "category_id": catID,
		"price_barteamer_cents": priceBarteamer, "price_helfer_cents": priceHelfer,
	}, func(tx pgx.Tx) (int64, error) {
		item, err := store.CreateItem(ctx, tx, &model.Item{
			CategoryID:     catID,
			Name:           name,
			PriceBarteamer: priceBarteamer,
			PriceHelfer:    priceHelfer,
		})
		if err != nil {
			return 0, err
		}
		return item.ID, nil
	})
	if err != nil {
		return fmt.Errorf("create item: %w", err)
	}

	if err := h.renderAdminCategoryList(w, r); err != nil {
		return err
	}

	h.Renderer.AppendOOB(w, "toast", map[string]string{
		"Type":    "success",
		"Message": fmt.Sprintf("Artikel '%s' erstellt", name),
	})

	return nil
}

// ReorderItem handles POST /admin/items/{id}/reorder to change item order within its category.
func (h *Handler) ReorderItem(w http.ResponseWriter, r *http.Request) error {
	idStr := r.PathValue("id")
	id, err := strconv.ParseInt(idStr, 10, 64)
	if err != nil {
		return &handler.NotFoundError{Message: "Artikel nicht gefunden"}
	}

	direction := r.URL.Query().Get("direction")
	if direction == "" {
		direction = r.FormValue("direction")
	}

	ctx := r.Context()
	user := auth.UserFromContext(ctx)

	if err := h.mutate(ctx, user, "item.reorder", "item", map[string]any{"direction": direction},
		func(tx pgx.Tx) (int64, error) { return id, store.ReorderItem(ctx, tx, id, direction) }); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return &handler.NotFoundError{Message: "Artikel nicht gefunden"}
		}
		return fmt.Errorf("reorder item: %w", err)
	}

	return h.renderAdminCategoryList(w, r)
}

// EditItemForm handles GET /admin/items/{id}/edit and returns an edit modal fragment.
func (h *Handler) EditItemForm(w http.ResponseWriter, r *http.Request) error {
	idStr := r.PathValue("id")
	id, err := strconv.ParseInt(idStr, 10, 64)
	if err != nil {
		return &handler.NotFoundError{Message: "Artikel nicht gefunden"}
	}

	ctx := r.Context()
	db := h.Store.DB()

	item, err := store.GetItem(ctx, db, id)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return &handler.NotFoundError{Message: "Artikel nicht gefunden"}
		}
		return fmt.Errorf("edit item form: %w", err)
	}
	if item.DeletedAt != nil {
		return &handler.NotFoundError{Message: "Artikel nicht gefunden"}
	}

	data := struct {
		Item      *model.Item
		CSRFToken string
	}{
		Item:      item,
		CSRFToken: middleware.CSRFTokenFromContext(ctx),
	}

	h.Renderer.Fragment(w, r, "edit-item-modal", data)
	return nil
}

// UpdateItem handles POST /admin/items/{id}/update to modify a drink item.
func (h *Handler) UpdateItem(w http.ResponseWriter, r *http.Request) error {
	idStr := r.PathValue("id")
	id, err := strconv.ParseInt(idStr, 10, 64)
	if err != nil {
		return &handler.NotFoundError{Message: "Artikel nicht gefunden"}
	}

	name := strings.TrimSpace(r.FormValue("name"))
	if name == "" {
		return &handler.ValidationError{Message: "Artikelname darf nicht leer sein"}
	}
	if err := handler.ValidateTextLen(name, 255, "Artikelname"); err != nil {
		return err
	}

	priceBarteamer, err := parsePrice(r.FormValue("price_barteamer"), "Barteamer-Preis")
	if err != nil {
		return err
	}
	priceHelfer, err := parsePrice(r.FormValue("price_helfer"), "Helfer-Preis")
	if err != nil {
		return err
	}

	ctx := r.Context()
	user := auth.UserFromContext(ctx)

	if err := h.mutate(ctx, user, "item.update", "item", map[string]any{
		"name": name, "price_barteamer_cents": priceBarteamer, "price_helfer_cents": priceHelfer,
	}, func(tx pgx.Tx) (int64, error) {
		return id, store.UpdateItem(ctx, tx, id, name, priceBarteamer, priceHelfer)
	}); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return &handler.NotFoundError{Message: "Artikel nicht gefunden"}
		}
		return fmt.Errorf("update item: %w", err)
	}

	handler.Trigger(w, handler.EventCloseModal)
	if err := h.renderAdminCategoryList(w, r); err != nil {
		return err
	}

	h.Renderer.AppendOOB(w, "toast", map[string]string{
		"Type":    "success",
		"Message": fmt.Sprintf("Artikel '%s' aktualisiert", name),
	})

	return nil
}

// SoftDeleteItem handles POST /admin/items/{id}/delete to soft-delete a drink item.
func (h *Handler) SoftDeleteItem(w http.ResponseWriter, r *http.Request) error {
	idStr := r.PathValue("id")
	id, err := strconv.ParseInt(idStr, 10, 64)
	if err != nil {
		return &handler.NotFoundError{Message: "Artikel nicht gefunden"}
	}

	ctx := r.Context()
	db := h.Store.DB()

	// Fetch item name for toast before deleting.
	item, err := store.GetItem(ctx, db, id)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return &handler.NotFoundError{Message: "Artikel nicht gefunden"}
		}
		return fmt.Errorf("soft delete item: get: %w", err)
	}
	if item.DeletedAt != nil {
		return &handler.NotFoundError{Message: "Artikel nicht gefunden"}
	}

	user := auth.UserFromContext(ctx)
	if err := h.mutate(ctx, user, "item.delete", "item", map[string]any{"name": item.Name},
		func(tx pgx.Tx) (int64, error) { return id, store.SoftDeleteItem(ctx, tx, id) }); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return &handler.NotFoundError{Message: "Artikel nicht gefunden"}
		}
		return fmt.Errorf("soft delete item: %w", err)
	}

	handler.Trigger(w, handler.EventCloseModal)
	if err := h.renderAdminCategoryList(w, r); err != nil {
		return err
	}

	h.Renderer.AppendOOB(w, "toast", map[string]string{
		"Type":    "success",
		"Message": fmt.Sprintf("Artikel '%s' gelöscht", item.Name),
	})

	return nil
}
