package render

import (
	"html/template"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/schliz/deckel"
)

func file(s string) *fstest.MapFile { return &fstest.MapFile{Data: []byte(s)} }

func baseFS() fstest.MapFS {
	return fstest.MapFS{
		"layouts/base.html":     file(`{{define "layout"}}<html>{{template "content" .}}</html>{{end}}`),
		"partials/a.html":       file(`{{define "frag-a"}}A={{.}}{{end}}`),
		"components/b.html":     file(`{{define "frag-b"}}B={{.}}{{end}}`),
		"pages/home.html":       file(`{{define "content"}}home {{.}}{{end}}`),
		"pages/sub/page.html":   file(`{{define "content"}}sub{{end}}{{define "page-frag"}}PF{{end}}`),
		"pages/broken.html":     file(`{{define "content"}}ok-start {{.Missing.Field}}{{end}}`),
		"pages/other/page.html": file(`{{define "content"}}other{{end}}`),
	}
}

func TestRenderer(t *testing.T) {
	r, err := New(baseFS(), false, template.FuncMap{})
	if err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name     string
		do       func(w http.ResponseWriter, req *http.Request)
		htmx     bool
		wantCode int
		wantBody string
		notBody  string
	}{
		{"full page", func(w http.ResponseWriter, q *http.Request) { r.Page(w, q, "home", "x") }, false, 200, "<html>home x</html>", ""},
		{"htmx page", func(w http.ResponseWriter, q *http.Request) { r.Page(w, q, "home", "x") }, true, 200, "home x", "<html>"},
		{"nested page", func(w http.ResponseWriter, q *http.Request) { r.Page(w, q, "sub/page", nil) }, false, 200, "sub", ""},
		{"shared fragment", func(w http.ResponseWriter, q *http.Request) { r.Fragment(w, q, "frag-a", 1) }, false, 200, "A=1", ""},
		{"component fragment", func(w http.ResponseWriter, q *http.Request) { r.Fragment(w, q, "frag-b", 2) }, false, 200, "B=2", ""},
		{"page-defined fragment", func(w http.ResponseWriter, q *http.Request) { r.Fragment(w, q, "page-frag", nil) }, false, 200, "PF", ""},
		{"missing", func(w http.ResponseWriter, q *http.Request) { r.Fragment(w, q, "nope", nil) }, false, 500, "Internal Server Error", "nope"},
		{"exec error is buffered", func(w http.ResponseWriter, q *http.Request) { r.Page(w, q, "broken", "str") }, false, 500, "Internal Server Error", "ok-start"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest("GET", "/", nil)
			if tt.htmx {
				req.Header.Set("HX-Request", "true")
			}
			rec := httptest.NewRecorder()
			tt.do(rec, req)
			if rec.Code != tt.wantCode {
				t.Errorf("status = %d, want %d", rec.Code, tt.wantCode)
			}
			body := rec.Body.String()
			if !strings.Contains(body, tt.wantBody) {
				t.Errorf("body %q lacks %q", body, tt.wantBody)
			}
			if tt.notBody != "" && strings.Contains(body, tt.notBody) {
				t.Errorf("body %q must not contain %q", body, tt.notBody)
			}
			if tt.wantCode == 200 && !strings.HasPrefix(rec.Header().Get("Content-Type"), "text/html") {
				t.Errorf("content-type = %q", rec.Header().Get("Content-Type"))
			}
		})
	}
}

func TestAppendOOBBuffersOnError(t *testing.T) {
	fsys := baseFS()
	fsys["partials/bad.html"] = file(`{{define "bad"}}partial {{.Missing.Field}}{{end}}`)
	r, err := New(fsys, false, template.FuncMap{})
	if err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	r.AppendOOB(rec, "bad", "str")
	if rec.Body.Len() != 0 {
		t.Errorf("partial output written: %q", rec.Body.String())
	}
	r.AppendOOB(rec, "frag-a", 3)
	if rec.Body.String() != "A=3" {
		t.Errorf("body = %q", rec.Body.String())
	}
}

func TestDuplicateSharedDefineFailsStartup(t *testing.T) {
	fsys := baseFS()
	fsys["components/dup.html"] = file(`{{define "frag-a"}}other{{end}}`)
	_, err := New(fsys, false, template.FuncMap{})
	if err == nil || !strings.Contains(err.Error(), `"frag-a"`) {
		t.Fatalf("err = %v, want duplicate define error", err)
	}
}

func TestDuplicatePageFragmentFailsStartup(t *testing.T) {
	fsys := baseFS()
	fsys["pages/other/page.html"] = file(`{{define "content"}}x{{end}}{{define "page-frag"}}dup{{end}}`)
	if _, err := New(fsys, false, template.FuncMap{}); err == nil {
		t.Fatal("want duplicate page fragment error")
	}
}

func TestDeterministicLookup(t *testing.T) {
	for i := 0; i < 20; i++ {
		r, err := New(baseFS(), false, template.FuncMap{})
		if err != nil {
			t.Fatal(err)
		}
		rec := httptest.NewRecorder()
		r.Fragment(rec, httptest.NewRequest("GET", "/", nil), "frag-a", 7)
		if rec.Body.String() != "A=7" {
			t.Fatalf("iteration %d: %q", i, rec.Body.String())
		}
	}
}

func TestDevModeReparses(t *testing.T) {
	fsys := baseFS()
	r, err := New(fsys, true, template.FuncMap{})
	if err != nil {
		t.Fatal(err)
	}
	fsys["partials/a.html"] = file(`{{define "frag-a"}}changed{{end}}`)
	rec := httptest.NewRecorder()
	r.Fragment(rec, httptest.NewRequest("GET", "/", nil), "frag-a", nil)
	if rec.Body.String() != "changed" {
		t.Errorf("body = %q", rec.Body.String())
	}
}

// TestEmbeddedTemplatesParse guards the real template tree against duplicate
// shared defines and parse errors.
func TestEmbeddedTemplatesParse(t *testing.T) {
	fm := FuncMap()
	fm["cssFile"] = func() string { return "/static/css/styles.css" }
	fm["orgName"] = func() string { return "org" }
	fm["appName"] = func() string { return "app" }
	if _, err := New(deckel.Templates(), false, fm); err != nil {
		t.Fatal(err)
	}
}

func TestFormatCents(t *testing.T) {
	tests := []struct {
		in   int64
		want string
	}{
		{0, "0,00 €"}, {150, "1,50 €"}, {-250, "-2,50 €"}, {1234, "12,34 €"}, {5, "0,05 €"},
	}
	for _, tt := range tests {
		if got := formatCents(tt.in); got != tt.want {
			t.Errorf("formatCents(%d) = %q, want %q", tt.in, got, tt.want)
		}
	}
	if got := centsToEuros(150); got != "1,50" {
		t.Errorf("centsToEuros = %q", got)
	}
}

func TestCSSAsset(t *testing.T) {
	fsys := fstest.MapFS{"css/styles.css": file("body{}")}
	a, err := NewCSSAsset(fsys, "css/styles.css", false)
	if err != nil {
		t.Fatal(err)
	}
	p := a.Path()
	if !strings.HasPrefix(p, "/static/css/styles.") || !strings.HasSuffix(p, ".css") || p == "/static/css/styles.css" {
		t.Fatalf("path = %q", p)
	}
	rec := httptest.NewRecorder()
	if !a.ServeIfHashed(rec, httptest.NewRequest("GET", p, nil)) {
		t.Fatal("not served")
	}
	if rec.Body.String() != "body{}" || !strings.Contains(rec.Header().Get("Cache-Control"), "immutable") {
		t.Errorf("body=%q cc=%q", rec.Body.String(), rec.Header().Get("Cache-Control"))
	}
	if a.ServeIfHashed(httptest.NewRecorder(), httptest.NewRequest("GET", "/static/css/styles.deadbeefdeadbeef.css", nil)) {
		t.Error("stale hash must not be served")
	}

	missing, err := NewCSSAsset(fstest.MapFS{}, "css/styles.css", false)
	if err != nil || missing.Path() != "/static/css/styles.css" {
		t.Errorf("missing css: %v %q", err, missing.Path())
	}
}
