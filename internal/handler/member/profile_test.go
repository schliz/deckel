package member

import (
	"bytes"
	"encoding/csv"
	"strings"
	"testing"
	"time"

	"github.com/schliz/deckel/internal/model"
)

func TestCSVText(t *testing.T) {
	for in, want := range map[string]string{
		"":             "",
		"Bier":         "Bier",
		"=1+1":         "'=1+1",
		"+49":          "'+49",
		"-cmd":         "'-cmd",
		"@SUM(A1)":     "'@SUM(A1)",
		"\tx":          "'\tx",
		"\rx":          "'\rx",
		"a=b":          "a=b",
		"Storno: Bier": "Storno: Bier",
	} {
		if got := csvText(in); got != want {
			t.Errorf("csvText(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestWriteTransactionsCSV(t *testing.T) {
	formula := "=HYPERLINK(\"http://x\")"
	semi := "Bier; \"groß\"\nzwei"
	qty := 2
	cancelled := time.Now()
	txns := []model.Transaction{
		{CreatedAt: time.Date(2026, 1, 2, 3, 4, 0, 0, time.UTC), Description: &formula, Amount: -150, Type: "custom"},
		{CreatedAt: time.Date(2026, 1, 2, 3, 5, 0, 0, time.UTC), ItemTitle: &semi, Quantity: &qty, Amount: -300, Type: "purchase", CancelledAt: &cancelled},
		{CreatedAt: time.Date(2026, 1, 2, 3, 6, 0, 0, time.UTC), Amount: 1234, Type: "deposit"},
	}
	var buf bytes.Buffer
	if err := writeTransactionsCSV(&buf, txns); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(buf.String(), "Datum;Beschreibung;Menge;Betrag;Typ;Status\n") {
		t.Errorf("header: %q", buf.String())
	}

	r := csv.NewReader(&buf)
	r.Comma = ';'
	rows, err := r.ReadAll()
	if err != nil {
		t.Fatalf("output does not parse back as CSV: %v", err)
	}
	if len(rows) != 4 {
		t.Fatalf("rows = %d", len(rows))
	}
	if rows[1][1] != "'"+formula || rows[1][3] != "-1,50" {
		t.Errorf("row1 = %q", rows[1])
	}
	if rows[2][1] != semi || rows[2][2] != "2" || rows[2][5] != "Storniert" {
		t.Errorf("row2 = %q", rows[2])
	}
	if rows[3][3] != "12,34" || rows[3][5] != "Aktiv" {
		t.Errorf("row3 = %q", rows[3])
	}
}
