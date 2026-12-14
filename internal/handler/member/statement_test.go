package member

import (
	"testing"
	"time"

	"github.com/schliz/deckel/internal/store"
)

func TestParseMonth(t *testing.T) {
	now := time.Date(2026, 12, 14, 10, 0, 0, 0, time.UTC)
	start, end, err := ParseMonth("2026-12", now, 24)
	if err != nil || !start.Equal(time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)) || !end.Equal(time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)) {
		t.Fatalf("current month: %v %v %v", start, end, err)
	}
	if _, _, err := ParseMonth("2025-01", now, 24); err != nil {
		t.Errorf("oldest month rejected: %v", err)
	}
	for _, bad := range []string{
		"", "2026-13", "2026-00", "2026-1", "26-12", "2026/12", "2026-12-01", " 2026-12", "2026-12 ",
		"2026-12\n", "٢٠٢٦-١٢", "2027-01", "2024-12", "abcd-ef", "2026-1e",
	} {
		if _, _, err := ParseMonth(bad, now, 24); err == nil {
			t.Errorf("ParseMonth(%q) accepted", bad)
		}
	}
}

func TestRecentMonths(t *testing.T) {
	now := time.Date(2026, 3, 31, 23, 59, 0, 0, time.UTC)
	opts := RecentMonths(now, 24)
	if len(opts) != 24 || opts[0].Value != "2026-03" || opts[1].Value != "2026-02" || opts[23].Value != "2024-04" {
		t.Fatalf("unexpected options: first %v second %v last %v", opts[0], opts[1], opts[23])
	}
	if opts[0].Label != "März 2026" {
		t.Errorf("label = %q", opts[0].Label)
	}
	// Every offered month must be accepted by ParseMonth.
	for _, o := range opts {
		if _, _, err := ParseMonth(o.Value, now, 24); err != nil {
			t.Errorf("offered month %s rejected: %v", o.Value, err)
		}
	}
}

func TestNoticeTexts(t *testing.T) {
	item, desc, qty := "Bier", "Einzahlung Barabend", 3
	var n store.BookingNotice
	n.ItemTitle, n.Quantity, n.Type = &item, &qty, "purchase"
	n.CreatorKnown, n.CreatorIsKiosk = true, true
	if got := noticeTitle(n); got != "3x Bier" {
		t.Errorf("title = %q", got)
	}
	if got := noticeWho(n); got != "Kiosk" {
		t.Errorf("who = %q", got)
	}
	n = store.BookingNotice{}
	n.Description, n.Type, n.CreatorKnown = &desc, "deposit", true
	if noticeTitle(n) != desc || noticeWho(n) != "Admin" {
		t.Errorf("deposit notice: %q / %q", noticeTitle(n), noticeWho(n))
	}
	n = store.BookingNotice{}
	n.Type = "deposit"
	if noticeTitle(n) != "Einzahlung" || noticeWho(n) != "Unbekannt" {
		t.Errorf("empty notice: %q / %q", noticeTitle(n), noticeWho(n))
	}
}
