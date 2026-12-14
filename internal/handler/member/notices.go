package member

// Tab notices: bookings made on a member's tab by someone else.

import (
	"context"
	"fmt"
	"net/http"

	"github.com/schliz/deckel/internal/auth"
	"github.com/schliz/deckel/internal/money"
	"github.com/schliz/deckel/internal/store"
)

const noticesLimit = 50

// NoticeView is one line of the "Neue Buchungen" banner.
type NoticeView struct {
	Title  string
	Amount string
	Who    string
	Time   string
}

func (h *Handler) loadNotices(ctx context.Context, userID int64) ([]NoticeView, error) {
	notes, err := store.ListUnseenForeignBookings(ctx, h.Store.DB(), userID, noticesLimit)
	if err != nil {
		return nil, err
	}
	return buildNotices(notes), nil
}

func buildNotices(notes []store.BookingNotice) []NoticeView {
	out := make([]NoticeView, 0, len(notes))
	for _, n := range notes {
		out = append(out, NoticeView{
			Title:  noticeTitle(n),
			Amount: money.Format(n.Amount),
			Who:    noticeWho(n),
			Time:   n.CreatedAt.Format("02.01.2006 15:04"),
		})
	}
	return out
}

func noticeTitle(n store.BookingNotice) string {
	switch {
	case n.ItemTitle != nil && *n.ItemTitle != "":
		if n.Quantity != nil && *n.Quantity > 1 {
			return fmt.Sprintf("%dx %s", *n.Quantity, *n.ItemTitle)
		}
		return *n.ItemTitle
	case n.Description != nil && *n.Description != "":
		return *n.Description
	}
	switch n.Type {
	case "deposit":
		return "Einzahlung"
	case "cancellation":
		return "Storno"
	}
	return "Buchung"
}

func noticeWho(n store.BookingNotice) string {
	switch {
	case !n.CreatorKnown:
		return "Unbekannt"
	case n.CreatorIsKiosk:
		return "Kiosk"
	}
	return "Admin"
}

// MarkNotificationsSeen sets bookings_seen_at to now and removes the banner.
func (h *Handler) MarkNotificationsSeen(w http.ResponseWriter, r *http.Request) error {
	user := auth.UserFromContext(r.Context())
	if err := store.MarkBookingsSeen(r.Context(), h.Store.DB(), user.ID); err != nil {
		return fmt.Errorf("mark notifications seen: %w", err)
	}
	h.Renderer.Fragment(w, r, "booking-notices", MenuPageData{})
	return nil
}
