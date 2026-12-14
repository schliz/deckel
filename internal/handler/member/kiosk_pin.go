package member

// Optional kiosk PIN, managed on the profile page.

import (
	"fmt"
	"net/http"

	"github.com/schliz/deckel/internal/auth"
	"github.com/schliz/deckel/internal/handler"
	"github.com/schliz/deckel/internal/middleware"
	"github.com/schliz/deckel/internal/pin"
	"github.com/schliz/deckel/internal/store"
)

// KioskPinData is the view model of the PIN card on the profile page.
type KioskPinData struct {
	HasPin    bool
	CSRFToken string
}

// SetKioskPin sets, changes (action=set) or removes (action=remove) the
// member's kiosk PIN. The user is authenticated via SSO; the PIN has to be
// entered twice to catch typos.
func (h *Handler) SetKioskPin(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	user := auth.UserFromContext(ctx)
	if user.IsKiosk {
		return &handler.ForbiddenError{Message: "Für Kiosk-Konten nicht verfügbar"}
	}

	var msg string
	var hasPin bool
	switch r.FormValue("action") {
	case "remove":
		if err := store.SetKioskPinHash(ctx, h.Store.DB(), user.ID, nil); err != nil {
			return fmt.Errorf("remove kiosk pin: %w", err)
		}
		msg = "Kiosk-PIN entfernt."
	case "set":
		p := r.FormValue("pin")
		if err := pin.Validate(p); err != nil {
			return &handler.ValidationError{Message: err.Error()}
		}
		if p != r.FormValue("pin_confirm") {
			return &handler.ValidationError{Message: "Die PINs stimmen nicht überein"}
		}
		hash, err := pin.Hash(p)
		if err != nil {
			return fmt.Errorf("hash kiosk pin: %w", err)
		}
		if err := store.SetKioskPinHash(ctx, h.Store.DB(), user.ID, &hash); err != nil {
			return fmt.Errorf("set kiosk pin: %w", err)
		}
		hasPin = true
		msg = "Kiosk-PIN gespeichert."
	default:
		return &handler.ValidationError{Message: "Ungültige Aktion"}
	}

	h.Renderer.Fragment(w, r, "kiosk-pin-card", KioskPinData{HasPin: hasPin, CSRFToken: middleware.CSRFTokenFromContext(ctx)})
	h.Renderer.AppendOOB(w, "toast", map[string]string{"Type": "success", "Message": msg})
	return nil
}
