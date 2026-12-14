package admin

import (
	"context"
	"html/template"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/schliz/deckel/internal/auth"
	"github.com/schliz/deckel/internal/handler"
	"github.com/schliz/deckel/internal/ledger"
	"github.com/schliz/deckel/internal/model"
	"github.com/schliz/deckel/internal/render"
	"github.com/schliz/deckel/internal/store"
	"github.com/schliz/deckel/internal/testdb"
)

func getter(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

func TestParseAutomationPrivacySwitches(t *testing.T) {
	a, err := parseAutomation(getter(map[string]string{}), 0, "")
	if err != nil || a.ShowLeaderboard || a.AnonymizeDescs {
		t.Fatalf("absent checkboxes must be false: %+v %v", a, err)
	}
	a, err = parseAutomation(getter(map[string]string{"show_leaderboard": "true", "anonymize_descriptions": "true"}), 0, "")
	if err != nil || !a.ShowLeaderboard || !a.AnonymizeDescs {
		t.Fatalf("checked boxes must be true: %+v %v", a, err)
	}
	old := &model.Settings{ShowLeaderboard: true}
	upd := &model.Settings{AnonymizeDescriptions: true}
	got := strings.Join(changedSettings(old, upd), ",")
	if !strings.Contains(got, "show_leaderboard") || !strings.Contains(got, "anonymize_descriptions") {
		t.Errorf("changedSettings = %q", got)
	}
}

func TestParseAutomation(t *testing.T) {
	cases := []struct {
		name    string
		form    map[string]string
		months  int
		smtp    string
		wantErr string
		check   func(automationSettings) bool
	}{
		{name: "defaults off", form: map[string]string{}, months: 0, check: func(a automationSettings) bool {
			return !a.AutoAnonymize && a.ReminderSchedule == "off" && a.ReminderWeekday == 1 && a.ReminderMonthday == 1 &&
				a.ReminderLimitType == "warning" && !a.StatementEmail && !a.KioskHideBalances
		}},
		{name: "weekly ok", form: map[string]string{"reminder_schedule": "weekly", "reminder_weekday": "7"}, smtp: "smtp", check: func(a automationSettings) bool {
			return a.ReminderSchedule == "weekly" && a.ReminderWeekday == 7
		}},
		{name: "bad schedule", form: map[string]string{"reminder_schedule": "daily"}, wantErr: "Erinnerungsrhythmus"},
		{name: "bad limit type", form: map[string]string{"reminder_limit_type": "x"}, wantErr: "Limit"},
		{name: "weekday 0", form: map[string]string{"reminder_weekday": "0"}, wantErr: "Wochentag"},
		{name: "weekday 8", form: map[string]string{"reminder_weekday": "8"}, wantErr: "Wochentag"},
		{name: "weekday text", form: map[string]string{"reminder_weekday": "mo"}, wantErr: "Wochentag"},
		{name: "monthday 29", form: map[string]string{"reminder_monthday": "29"}, wantErr: "Tag im Monat"},
		{name: "monthday 28", form: map[string]string{"reminder_monthday": "28"}, check: func(a automationSettings) bool { return a.ReminderMonthday == 28 }},
		{name: "auto anonymize needs months", form: map[string]string{"auto_anonymize_enabled": "true"}, months: 0, wantErr: "Anonymisierungsfrist"},
		{name: "auto anonymize ok", form: map[string]string{"auto_anonymize_enabled": "true"}, months: 36, check: func(a automationSettings) bool { return a.AutoAnonymize }},
		{name: "scheduled mail needs smtp", form: map[string]string{"reminder_schedule": "monthly"}, wantErr: "SMTP"},
		{name: "statement needs smtp", form: map[string]string{"statement_email_enabled": "true"}, wantErr: "SMTP"},
		{name: "statement ok", form: map[string]string{"statement_email_enabled": "true"}, smtp: "smtp", check: func(a automationSettings) bool { return a.StatementEmail }},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			a, err := parseAutomation(getter(c.form), c.months, c.smtp)
			if c.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), c.wantErr) {
					t.Fatalf("err = %v, want containing %q", err, c.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if c.check != nil && !c.check(a) {
				t.Errorf("unexpected result %+v", a)
			}
		})
	}
}

func TestParseUserListParams(t *testing.T) {
	p := parseUserListParams(map[string][]string{
		"q": {"  anna  "}, "filter": {"bogus; DROP TABLE users"}, "sort": {"password"}, "dir": {"sideways"},
	})
	if p.Search != "anna" || p.Filter != store.UserFilterAll || p.Sort != store.UserSortBalance || p.Dir != store.SortAsc {
		t.Errorf("not whitelisted: %+v", p)
	}
	p = parseUserListParams(map[string][]string{"filter": {"negative"}, "sort": {"name"}, "dir": {"desc"}})
	if p.Filter != "negative" || p.Sort != "name" || p.Dir != "desc" {
		t.Errorf("valid values lost: %+v", p)
	}
	long := strings.Repeat("ä", 500)
	if got := parseUserListParams(map[string][]string{"q": {long}}).Search; len([]rune(got)) != maxSearchLen {
		t.Errorf("search not truncated: %d runes", len([]rune(got)))
	}
	// Defaults are omitted from the URL state.
	if v := parseUserListParams(nil).values(); len(v) != 0 {
		t.Errorf("default state encoded: %v", v)
	}
	// Clicking the active ascending column flips to descending.
	cols := parseUserListParams(nil).sortColumns()
	if !strings.Contains(cols["balance"].URL, "dir=desc") || !strings.Contains(cols["name"].URL, "dir=asc") {
		t.Errorf("sort links: %+v", cols)
	}
}

func TestParseBulkDeposits(t *testing.T) {
	names := map[int64]string{1: "Anna", 2: "Ben", 3: "Cem"}
	k1, k2 := ledger.NewKey(), ledger.NewKey()
	form := map[string][]string{
		"amount_1": {"10,50"}, "key_1": {k1},
		"amount_2": {"  "}, "key_2": {ledger.NewKey()}, // empty: skipped
		"amount_3": {""},
		"note":     {"x"},
	}
	entries, bad := parseBulkDeposits(form, names)
	if len(bad) != 0 || len(entries) != 1 || entries[0].UserID != 1 || entries[0].Cents != 1050 || entries[0].Key != k1 {
		t.Fatalf("entries=%+v bad=%v", entries, bad)
	}

	form["amount_2"] = []string{"abc"}
	form["key_2"] = []string{k2}
	form["amount_3"] = []string{"-5"}
	form["key_3"] = []string{k2}
	form["amount_99"] = []string{"5"}
	form["key_99"] = []string{k2}
	_, bad = parseBulkDeposits(form, names)
	if len(bad) != 3 {
		t.Fatalf("bad = %v, want 3 entries (Ben, Cem, unknown 99)", bad)
	}
	joined := strings.Join(bad, "|")
	for _, want := range []string{"Ben", "Cem", "99"} {
		if !strings.Contains(joined, want) {
			t.Errorf("bad rows %q do not mention %s", joined, want)
		}
	}

	// Missing/invalid idempotency key means a stale form.
	_, bad = parseBulkDeposits(map[string][]string{"amount_1": {"5"}}, names)
	if len(bad) != 1 || !strings.Contains(bad[0], "veraltet") {
		t.Errorf("missing key: %v", bad)
	}
	// Zero and too large are rejected.
	_, bad = parseBulkDeposits(map[string][]string{"amount_1": {"0"}, "key_1": {k1}, "amount_2": {"99999999"}, "key_2": {k2}}, names)
	if len(bad) != 2 {
		t.Errorf("zero/too large: %v", bad)
	}
}

func TestSummarizeBad(t *testing.T) {
	var bad []string
	for i := 0; i < 12; i++ {
		bad = append(bad, "x")
	}
	if got := summarizeBad(bad); !strings.HasSuffix(got, "und 2 weitere") {
		t.Errorf("got %q", got)
	}
}

func TestFormatAuditValue(t *testing.T) {
	tests := []struct {
		key string
		v   any
		out string
	}{
		{"count", float64(3), "3"},
		{"amount_cents", float64(1050), "10,50 €"},
		{"ok", true, "ja"},
		{"x", nil, "–"},
		{"changed", []any{"a", "b"}, "a, b"},
		{"s", "<b>", "<b>"}, // escaping is the template's job
	}
	for _, tt := range tests {
		if got := formatAuditValue(tt.key, tt.v); got != tt.out {
			t.Errorf("formatAuditValue(%q,%v) = %q, want %q", tt.key, tt.v, got, tt.out)
		}
	}
	d := auditDetails(map[string]any{"b": float64(1), "a": "x"})
	if len(d) != 2 || d[0].Key != "a" {
		t.Errorf("details not sorted: %+v", d)
	}
	if auditActionLabel("user.deposit") != "Einzahlung" || auditActionLabel("unknown.x") != "unknown.x" {
		t.Error("action label map")
	}
}

// newTestRenderer loads the real templates.
func newTestRenderer(t *testing.T) *render.Renderer {
	t.Helper()
	fm := render.FuncMap()
	fm["cssFile"] = func() string { return "/static/css/styles.css" }
	fm["orgName"] = func() string { return "Org" }
	fm["appName"] = func() string { return "Deckel" }
	r, err := render.New(os.DirFS("../../../templates"), false, template.FuncMap(fm))
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestAdminPagesRender(t *testing.T) {
	r := newTestRenderer(t)
	user := &auth.RequestUser{ID: 1, Email: "a@x", GivenName: "A", IsAdmin: true}
	settings := &model.Settings{PaginationSize: 10, ReminderSchedule: "weekly", ReminderWeekday: 3, ReminderMonthday: 5, ReminderLimitType: "hard"}
	ub := model.UserWithBalance{User: model.User{ID: 2, Email: "b@x", FullName: "Bea <script>", IsActive: true, CreatedAt: time.Now()}, Balance: -500}

	params := parseUserListParams(map[string][]string{"q": {"a&b"}, "sort": {"name"}, "dir": {"desc"}})
	render := func(page string, data any) string {
		t.Helper()
		w := httptest.NewRecorder()
		r.Page(w, httptest.NewRequest("GET", "/", nil), page, data)
		if w.Code != 200 {
			t.Fatalf("%s: status %d: %s", page, w.Code, w.Body.String())
		}
		return w.Body.String()
	}

	out := render("admin/users", AdminUsersPageData{
		User: user, Users: []model.UserWithBalance{ub}, Settings: settings, ActivePage: "admin-users",
		Page: 2, TotalPages: 3, Search: params.Search, Filter: params.Filter, Sort: params.Sort, Dir: params.Dir,
		Query: params.values().Encode(), Filters: userFilterOptions, Cols: params.sortColumns(),
	})
	for _, want := range []string{`id="uf-q"`, `aria-sort="descending"`, `page=3`, `q=a%26b`, `Bea &lt;script&gt;`} {
		if !strings.Contains(out, want) {
			t.Errorf("users page lacks %q", want)
		}
	}

	out = render("admin/deposits", BulkDepositsPageData{
		User: user, Settings: settings, ActivePage: "admin-deposits",
		Rows: []bulkRow{{User: ub, Key: ledger.NewKey()}}, DefaultNote: bulkDefaultNote,
	})
	for _, want := range []string{`name="amount_2"`, `name="key_2"`, `data-quick-amount="20"`, `data-quick-target="#amt-2"`} {
		if !strings.Contains(out, want) {
			t.Errorf("deposits page lacks %q", want)
		}
	}

	evt := store.AuditEvent{ID: 1, CreatedAt: time.Now(), ActorEmail: "a@x", Action: "user.deposit", TargetType: "user",
		Details: map[string]any{"note": "<img src=x onerror=alert(1)>", "amount_cents": float64(500)}}
	out = render("admin/audit", AuditPageData{
		User: user, Settings: settings, ActivePage: "admin-audit", Actions: auditActionOptions(), Page: 1, TotalPages: 2,
		Rows: []auditRow{{Event: evt, ActionLabel: "Einzahlung", Target: "Nutzer #2", Details: auditDetails(evt.Details)}},
	})
	if strings.Contains(out, "<img src=x") || !strings.Contains(out, "&lt;img src=x") {
		t.Error("audit details not escaped")
	}

	out = render("admin/settings", AdminSettingsPageData{User: user, Settings: settings, ActivePage: "admin-settings"})
	for _, want := range []string{`id="s-reminder_schedule"`, `name="kiosk_hide_balances"`, `name="auto_anonymize_enabled"`} {
		if !strings.Contains(out, want) {
			t.Errorf("settings page lacks %q", want)
		}
	}

	w := httptest.NewRecorder()
	r.Fragment(w, httptest.NewRequest("GET", "/", nil), "bulk-deposit-result", bulkResult{Count: 2, TotalCents: 1500, Replayed: 1, Failures: []bulkFailure{{"Ben", "Ungültiger Betrag"}}})
	if !strings.Contains(w.Body.String(), "Ben: Ungültiger Betrag") {
		t.Errorf("result fragment: %s", w.Body.String())
	}
}

func TestKioskPrivacyTemplates(t *testing.T) {
	r := newTestRenderer(t)
	users := []model.UserWithBalance{
		{User: model.User{ID: 5, FullName: "Blocked Bob"}, Balance: -9000},
		{User: model.User{ID: 6, FullName: "Rich Rita"}, Balance: 4200},
	}
	for _, hide := range []bool{false, true} {
		settings := &model.Settings{HardLimitEnabled: true, HardSpendingLimit: 5000, KioskHideBalances: hide, MaxItemQuantity: 5}
		w := httptest.NewRecorder()
		r.Page(w, httptest.NewRequest("GET", "/", nil), "kiosk/users", map[string]any{
			"Item": model.Item{ID: 1, Name: "Bier"}, "Users": users, "Settings": settings,
		})
		out := w.Body.String()
		if hide {
			if strings.Contains(out, "42,00") || strings.Contains(out, "90,00") || strings.Contains(out, "Limit erreicht") {
				t.Error("balances leaked in privacy mode")
			}
			if strings.Count(out, "gesperrt") != 1 {
				t.Errorf("want exactly one gesperrt badge, got %d", strings.Count(out, "gesperrt"))
			}
		} else if !strings.Contains(out, "42,00") || !strings.Contains(out, "Limit erreicht") {
			t.Error("normal mode lost balances")
		}

		w = httptest.NewRecorder()
		r.Page(w, httptest.NewRequest("GET", "/", nil), "kiosk/confirm", map[string]any{
			"Item": model.Item{ID: 1, Name: "Bier"}, "TargetUser": &users[0], "UnitPrice": int64(300), "Settings": settings,
			"IsBlocked": true, "IsLowBalance": true, "IdempotencyKey": ledger.NewKey(),
		})
		out = w.Body.String()
		if hide && (strings.Contains(out, "90,00") || strings.Contains(out, "data-balance") || strings.Contains(out, "Niedriges Guthaben")) {
			t.Error("confirm page leaks balance in privacy mode")
		}
		if !hide && !strings.Contains(out, "90,00") {
			t.Error("confirm page lost balance in normal mode")
		}
	}
}

func TestBulkDepositsIdempotentResubmit(t *testing.T) {
	pool := testdb.New(t)
	st := store.New(pool)
	ctx := context.Background()
	h := &Handler{Base: &handler.Base{Store: st}}

	admin := testdb.CreateUser(t, pool, "bulkadmin")
	u1 := testdb.CreateUser(t, pool, "bulk1")
	u2 := testdb.CreateUser(t, pool, "bulk2")
	reqUser := &auth.RequestUser{ID: admin, Email: "bulkadmin@test.example", IsAdmin: true}
	names := map[int64]string{u1: "Eins", u2: "Zwei"}
	entries := []bulkEntry{
		{UserID: u1, Cents: 1000, Key: ledger.NewKey()},
		{UserID: u2, Cents: 550, Key: ledger.NewKey()},
	}

	res := h.bookBulk(ctx, reqUser, entries, "Barabend", names)
	if res.Count != 2 || res.TotalCents != 1550 || res.Replayed != 0 || len(res.Failures) != 0 {
		t.Fatalf("first submit: %+v", res)
	}
	// Same keys again: nothing is booked a second time.
	res = h.bookBulk(ctx, reqUser, entries, "Barabend", names)
	if res.Count != 0 || res.Replayed != 2 || res.TotalCents != 0 {
		t.Fatalf("resubmit: %+v", res)
	}
	for id, want := range map[int64]int64{u1: 1000, u2: 550} {
		ub, err := store.GetUserWithBalance(ctx, pool, id)
		if err != nil {
			t.Fatal(err)
		}
		if ub.Balance != want {
			t.Errorf("user %d balance = %d, want %d", id, ub.Balance, want)
		}
	}

	// A row that cannot be booked (kiosk account) fails alone.
	var kiosk int64
	if err := pool.QueryRow(ctx, `INSERT INTO users (email, full_name, given_name, family_name, is_active, is_kiosk)
		VALUES ($1,'K','K','K',TRUE,TRUE) RETURNING id`, testdb.UniqueEmail("kiosk")).Scan(&kiosk); err != nil {
		t.Fatal(err)
	}
	res = h.bookBulk(ctx, reqUser, []bulkEntry{
		{UserID: kiosk, Cents: 100, Key: ledger.NewKey()},
		{UserID: u1, Cents: 100, Key: ledger.NewKey()},
	}, "x", map[int64]string{kiosk: "Kiosk", u1: "Eins"})
	if res.Count != 1 || len(res.Failures) != 1 || res.Failures[0].Name != "Kiosk" {
		t.Fatalf("partial: %+v", res)
	}

	// Per-row audit events carry the bulk marker.
	var n int
	if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM audit_events WHERE action='user.deposit' AND target_id=$1 AND details->>'bulk'='true'`, u1).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 2 {
		t.Errorf("audit events for u1 = %d, want 2", n)
	}
}
