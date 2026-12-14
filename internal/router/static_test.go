package router

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/schliz/deckel/internal/render"
)

func TestStaticHandler(t *testing.T) {
	fsys := fstest.MapFS{
		"css/styles.css": {Data: []byte("body{}")},
		"js/app.js":      {Data: []byte("1")},
		"icons/a.png":    {Data: []byte("png")},
	}
	css, err := render.NewCSSAsset(fsys, "css/styles.css", false)
	if err != nil {
		t.Fatal(err)
	}
	h := StaticHandler(fsys, css, false)

	tests := []struct {
		name, method, path string
		want               int
		wantCache          string
	}{
		{"file", "GET", "/static/js/app.js", 200, "public, max-age=86400"},
		{"hashed css", "GET", css.Path(), 200, "public, max-age=31536000, immutable"},
		{"stale hashed css", "GET", "/static/css/styles.0123456789abcdef.css", 404, ""},
		{"dir", "GET", "/static/js/", 404, ""},
		{"dir no slash", "GET", "/static/js", 404, ""},
		{"root", "GET", "/static/", 404, ""},
		{"top dir", "GET", "/static/css", 404, ""},
		{"missing", "GET", "/static/nope.js", 404, ""},
		{"traversal", "GET", "/static/../secret", 404, ""},
		{"post", "POST", "/static/js/app.js", 405, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, httptest.NewRequest(tt.method, tt.path, nil))
			if rec.Code != tt.want {
				t.Fatalf("status = %d, want %d (body %q)", rec.Code, tt.want, rec.Body.String())
			}
			if tt.wantCache != "" && rec.Header().Get("Cache-Control") != tt.wantCache {
				t.Errorf("cache-control = %q", rec.Header().Get("Cache-Control"))
			}
			if tt.want == 404 && strings.Contains(rec.Body.String(), "<a href") {
				t.Errorf("listing leaked: %s", rec.Body.String())
			}
		})
	}
}

func TestStaticHandlerDevMode(t *testing.T) {
	h := StaticHandler(fstest.MapFS{"js/app.js": {Data: []byte("1")}}, nil, true)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/static/js/app.js", nil))
	if rec.Header().Get("Cache-Control") != "no-cache" {
		t.Errorf("cache-control = %q", rec.Header().Get("Cache-Control"))
	}
}
