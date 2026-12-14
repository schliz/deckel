package handler

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/schliz/deckel/internal/ledger"
	"github.com/schliz/deckel/internal/render"
	"github.com/schliz/deckel/internal/store"
)

func testBase(t *testing.T) *Base {
	t.Helper()
	dir := t.TempDir()
	write := func(rel, content string) {
		p := filepath.Join(dir, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("pages/error.html", `{{define "layout"}}PAGE {{.ErrorCode}} {{.ErrorMessage}}{{end}}{{define "content"}}CONTENT {{.ErrorCode}}{{end}}`)
	write("components/toast.html", `{{define "toast"}}TOAST {{.Type}}: {{.Message}}{{end}}`)
	r, err := render.New(os.DirFS(dir), false, render.FuncMap())
	if err != nil {
		t.Fatal(err)
	}
	return &Base{Renderer: r}
}

func serve(b *Base, fn AppHandler, htmx bool) *httptest.ResponseRecorder {
	req := httptest.NewRequest("POST", "/x", nil)
	if htmx {
		req.Header.Set("HX-Request", "true")
	}
	rec := httptest.NewRecorder()
	b.Wrap(fn)(rec, req)
	return rec
}

func TestWrapStatusMapping(t *testing.T) {
	b := testBase(t)
	tests := []struct {
		name string
		err  error
		code int
		msg  string
	}{
		{"not found", &NotFoundError{Message: "weg"}, 404, "weg"},
		{"wrapped not found", fmt.Errorf("ctx: %w", &NotFoundError{Message: "weg"}), 404, "weg"},
		{"forbidden", &ForbiddenError{Message: "nein"}, 403, "nein"},
		{"validation", &ValidationError{Message: "falsch"}, 400, "falsch"},
		{"ledger not found", &ledger.Error{Kind: ledger.NotFound, Msg: "L404"}, 404, "L404"},
		{"ledger forbidden", &ledger.Error{Kind: ledger.Forbidden, Msg: "L403"}, 403, "L403"},
		{"ledger invalid", &ledger.Error{Kind: ledger.Invalid, Msg: "L400"}, 400, "L400"},
		{"ledger conflict", &ledger.Error{Kind: ledger.Conflict, Msg: "L409"}, 409, "L409"},
		{"wrapped ledger conflict", fmt.Errorf("x: %w", &ledger.Error{Kind: ledger.Conflict, Msg: "L409"}), 409, "L409"},
		{"store not found", fmt.Errorf("get: %w", store.ErrNotFound), 404, "Nicht gefunden"},
		{"internal", errors.New("db exploded: secret"), 500, "Interner Serverfehler"},
	}
	for _, tc := range tests {
		rec := serve(b, func(w http.ResponseWriter, r *http.Request) error { return tc.err }, true)
		if rec.Code != tc.code {
			t.Errorf("%s: code = %d, want %d", tc.name, rec.Code, tc.code)
		}
		body := rec.Body.String()
		if !strings.Contains(body, "TOAST error: "+tc.msg) {
			t.Errorf("%s: body = %q", tc.name, body)
		}
		if strings.Contains(body, "secret") {
			t.Errorf("%s: internal error leaked: %q", tc.name, body)
		}
	}
}

func TestHandleErrorHTMXHeaders(t *testing.T) {
	b := testBase(t)
	rec := serve(b, func(w http.ResponseWriter, r *http.Request) error {
		Trigger(w, EventCloseModal)
		return &ValidationError{Message: "falsch"}
	}, true)

	if got := rec.Header().Get("HX-Reswap"); got != "none" {
		t.Errorf("HX-Reswap = %q, want none", got)
	}
	if got := rec.Header().Get("Content-Type"); !strings.HasPrefix(got, "text/html") {
		t.Errorf("Content-Type = %q", got)
	}
	if got := rec.Header().Get("HX-Trigger"); got != "" {
		t.Errorf("HX-Trigger must not fire on errors, got %q", got)
	}
	if rec.Code != 400 {
		t.Errorf("code = %d", rec.Code)
	}
}

// headerCheckWriter records the header state at the moment of WriteHeader.
type headerCheckWriter struct {
	*httptest.ResponseRecorder
	atWriteHeader http.Header
}

func (w *headerCheckWriter) WriteHeader(code int) {
	if w.atWriteHeader == nil {
		w.atWriteHeader = w.Header().Clone()
	}
	w.ResponseRecorder.WriteHeader(code)
}

func (w *headerCheckWriter) Write(p []byte) (int, error) {
	if w.atWriteHeader == nil {
		w.atWriteHeader = w.Header().Clone()
	}
	return w.ResponseRecorder.Write(p)
}

func TestHandleErrorSetsHeadersBeforeWriteHeader(t *testing.T) {
	b := testBase(t)
	for _, htmx := range []bool{true, false} {
		req := httptest.NewRequest("GET", "/x", nil)
		if htmx {
			req.Header.Set("HX-Request", "true")
		}
		w := &headerCheckWriter{ResponseRecorder: httptest.NewRecorder()}
		b.Wrap(func(http.ResponseWriter, *http.Request) error { return &NotFoundError{} })(w, req)

		if ct := w.atWriteHeader.Get("Content-Type"); !strings.HasPrefix(ct, "text/html") {
			t.Errorf("htmx=%v: Content-Type at WriteHeader = %q", htmx, ct)
		}
		if htmx && w.atWriteHeader.Get("HX-Reswap") != "none" {
			t.Errorf("HX-Reswap not set before WriteHeader")
		}
		if !htmx && w.atWriteHeader.Get("HX-Reswap") != "" {
			t.Errorf("non-HTMX response must not carry HX-Reswap")
		}
	}
}

func TestHandleErrorFullPage(t *testing.T) {
	b := testBase(t)
	rec := serve(b, func(w http.ResponseWriter, r *http.Request) error { return &ForbiddenError{Message: "nein"} }, false)
	if rec.Code != 403 || !strings.Contains(rec.Body.String(), "PAGE 403 nein") {
		t.Errorf("code=%d body=%q", rec.Code, rec.Body.String())
	}
}

func TestNotFoundHandler(t *testing.T) {
	b := testBase(t)
	req := httptest.NewRequest("GET", "/nope", nil)
	req.Header.Set("HX-Request", "true")
	rec := httptest.NewRecorder()
	b.NotFoundHandler()(rec, req)
	if rec.Code != 404 || rec.Header().Get("HX-Reswap") != "none" {
		t.Errorf("code=%d reswap=%q", rec.Code, rec.Header().Get("HX-Reswap"))
	}
}

func TestTriggerMerge(t *testing.T) {
	rec := httptest.NewRecorder()
	Trigger(rec, EventCloseModal)
	Trigger(rec, EventBalanceChanged, EventCloseModal)
	want := `{"deckel:balanceChanged":{},"deckel:closeModal":{}}`
	if got := rec.Header().Get("HX-Trigger"); got != want {
		t.Errorf("HX-Trigger = %q, want %q", got, want)
	}
}

func TestTriggerMergesExistingForms(t *testing.T) {
	rec := httptest.NewRecorder()
	rec.Header().Set("HX-Trigger", "foo, bar")
	Trigger(rec, "baz")
	if got := rec.Header().Get("HX-Trigger"); got != `{"bar":{},"baz":{},"foo":{}}` {
		t.Errorf("plain list merge: %q", got)
	}

	rec = httptest.NewRecorder()
	rec.Header().Set("HX-Trigger", `{"showMessage":"hi"}`)
	Trigger(rec, "baz")
	if got := rec.Header().Get("HX-Trigger"); got != `{"baz":{},"showMessage":"hi"}` {
		t.Errorf("json merge: %q", got)
	}

	rec = httptest.NewRecorder()
	Trigger(rec)
	if rec.Header().Get("HX-Trigger") != "" {
		t.Error("no events must not set the header")
	}
}
