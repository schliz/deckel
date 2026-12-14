package member

// Monthly statement on the profile page: totals per booking type for one
// month, plus a CSV download.

import (
	"bytes"
	"encoding/csv"
	"fmt"
	"net/http"
	"regexp"
	"time"

	"github.com/schliz/deckel/internal/auth"
	"github.com/schliz/deckel/internal/handler"
	"github.com/schliz/deckel/internal/money"
	"github.com/schliz/deckel/internal/store"
)

// statementMonths is how many months (including the current one) the picker offers.
const statementMonths = 24

var monthRe = regexp.MustCompile(`^[0-9]{4}-(0[1-9]|1[0-2])$`)

// MonthOption is one entry of the month picker.
type MonthOption struct {
	Value    string // YYYY-MM
	Label    string // "Dezember 2026"
	Selected bool
}

var germanMonths = [...]string{"Januar", "Februar", "März", "April", "Mai", "Juni", "Juli", "August", "September", "Oktober", "November", "Dezember"}

func monthLabel(t time.Time) string {
	return fmt.Sprintf("%s %d", germanMonths[t.Month()-1], t.Year())
}

func monthStart(year int, month time.Month, loc *time.Location) time.Time {
	return time.Date(year, month, 1, 0, 0, 0, 0, loc)
}

// RecentMonths lists the last n months ending with the month of now, newest first.
func RecentMonths(now time.Time, n int) []MonthOption {
	cur := monthStart(now.Year(), now.Month(), now.Location())
	opts := make([]MonthOption, 0, n)
	for i := 0; i < n; i++ {
		m := cur.AddDate(0, -i, 0)
		opts = append(opts, MonthOption{Value: m.Format("2006-01"), Label: monthLabel(m)})
	}
	return opts
}

// ParseMonth strictly parses "YYYY-MM" and returns the half-open interval
// [start, end) of that month in now's location. The month must lie within the
// last n months (including the current one).
func ParseMonth(s string, now time.Time, n int) (start, end time.Time, err error) {
	if !monthRe.MatchString(s) {
		return start, end, fmt.Errorf("ungültiger Monat")
	}
	t, err := time.ParseInLocation("2006-01", s, now.Location())
	if err != nil {
		return start, end, fmt.Errorf("ungültiger Monat")
	}
	cur := monthStart(now.Year(), now.Month(), now.Location())
	oldest := cur.AddDate(0, -(n - 1), 0)
	if t.After(cur) || t.Before(oldest) {
		return start, end, fmt.Errorf("Monat außerhalb des Zeitraums")
	}
	return t, t.AddDate(0, 1, 0), nil
}

// StatementData is the view model of the statement block.
type StatementData struct {
	Month          string
	MonthLabel     string
	Options        []MonthOption
	Totals         store.StatementTotals
	ClosingBalance int64
}

func (h *Handler) buildStatement(r *http.Request, month string) (*StatementData, time.Time, time.Time, error) {
	ctx := r.Context()
	user := auth.UserFromContext(ctx)
	now := time.Now()
	start, end, err := ParseMonth(month, now, statementMonths)
	if err != nil {
		return nil, start, end, &handler.ValidationError{Message: "Ungültiger Monat"}
	}
	totals, err := store.GetStatementTotals(ctx, h.Store.DB(), user.ID, start, end)
	if err != nil {
		return nil, start, end, err
	}
	closing, err := store.GetBalanceAsOf(ctx, h.Store.DB(), user.ID, end)
	if err != nil {
		return nil, start, end, err
	}
	opts := RecentMonths(now, statementMonths)
	for i := range opts {
		opts[i].Selected = opts[i].Value == month
	}
	return &StatementData{
		Month:          month,
		MonthLabel:     monthLabel(start),
		Options:        opts,
		Totals:         totals,
		ClosingBalance: closing,
	}, start, end, nil
}

// StatementFragment renders the statement block for ?month=YYYY-MM.
func (h *Handler) StatementFragment(w http.ResponseWriter, r *http.Request) error {
	data, _, _, err := h.buildStatement(r, r.URL.Query().Get("month"))
	if err != nil {
		return err
	}
	h.Renderer.Fragment(w, r, "statement", data)
	return nil
}

// StatementCSV downloads the month's transactions as CSV (';' separated).
func (h *Handler) StatementCSV(w http.ResponseWriter, r *http.Request) error {
	data, start, end, err := h.buildStatement(r, r.URL.Query().Get("month"))
	if err != nil {
		return err
	}
	user := auth.UserFromContext(r.Context())
	txns, err := store.ListTransactionsInRange(r.Context(), h.Store.DB(), user.ID, start, end)
	if err != nil {
		return fmt.Errorf("statement csv: %w", err)
	}
	var buf bytes.Buffer
	buf.WriteString("\xef\xbb\xbf") // BOM: Excel detects UTF-8
	if err := writeTransactionsCSV(&buf, txns); err != nil {
		return fmt.Errorf("statement csv: %w", err)
	}
	cw := csv.NewWriter(&buf)
	cw.Comma = ';'
	if err := cw.Write([]string{end.AddDate(0, 0, -1).Format("02.01.2006"), "Endsaldo", "", money.FormatPlain(data.ClosingBalance), "", ""}); err != nil {
		return err
	}
	cw.Flush()
	if err := cw.Error(); err != nil {
		return err
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="deckel-kontoauszug-%s.csv"`, data.Month))
	_, err = w.Write(buf.Bytes())
	return err
}
