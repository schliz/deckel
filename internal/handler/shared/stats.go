package shared

import (
	"net/http"

	"github.com/schliz/deckel/internal/auth"
	"github.com/schliz/deckel/internal/handler"
)

// HeaderStats renders the header-stats component for initial page load and
// for refreshes triggered by the deckel:balanceChanged event.
func (h *Handler) HeaderStats(w http.ResponseWriter, r *http.Request) error {
	data, err := handler.HeaderStatsData(r.Context(), h.Store.DB(), auth.UserFromContext(r.Context()))
	if err != nil {
		return err
	}
	h.Renderer.Fragment(w, r, "header-stats", data)
	return nil
}
