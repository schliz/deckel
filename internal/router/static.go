package router

import (
	"io/fs"
	"net/http"
	"strings"

	"github.com/schliz/deckel/internal/render"
)

// registerStatic wires the routes that must bypass auth: the health check,
// the static file server (with cache headers), and the PWA assets served
// from the URL root.
func registerStatic(mux *http.ServeMux, d Deps) {
	// Health check - outside middleware (no auth needed).
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		if err := d.DBPool.Ping(r.Context()); err != nil {
			w.WriteHeader(http.StatusServiceUnavailable)
			w.Write([]byte("database unreachable"))
			return
		}
		w.WriteHeader(http.StatusOK)
		w.Write([]byte("ok"))
	})

	// Static file server - outside auth middleware.
	mux.Handle("/static/", StaticHandler(d.StaticFS, d.CSS, d.Config.DevMode))

	// PWA assets served from root - must bypass auth (see OAUTH2_PROXY_SKIP_AUTH_REGEX).
	rootFile := func(cache, name string) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Cache-Control", cache)
			http.ServeFileFS(w, r, d.StaticFS, name)
		}
	}
	mux.HandleFunc("GET /sw.js", rootFile("no-cache", "js/sw.js"))
	mux.HandleFunc("GET /manifest.json", rootFile("public, max-age=86400", "manifest.json"))
	mux.HandleFunc("GET /favicon.ico", rootFile("public, max-age=86400", "icons/favicon.ico"))
}

// StaticHandler serves files below /static/ from fsys. Directory requests
// answer 404 (no listings). If css is non-nil, its content-hashed URL is
// served from memory.
func StaticHandler(fsys fs.FS, css *render.CSSAsset, devMode bool) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, "Method Not Allowed", http.StatusMethodNotAllowed)
			return
		}
		if css != nil && css.ServeIfHashed(w, r) {
			return
		}

		name := strings.TrimPrefix(r.URL.Path, "/static/")
		if name == "" || strings.HasSuffix(name, "/") || !fs.ValidPath(name) {
			http.NotFound(w, r)
			return
		}
		info, err := fs.Stat(fsys, name)
		if err != nil || info.IsDir() {
			http.NotFound(w, r)
			return
		}

		setStaticCacheHeaders(w, name, devMode)
		http.ServeFileFS(w, r, fsys, name)
	})
}

// setStaticCacheHeaders adds cache headers based on file type. In dev mode
// everything is no-cache.
func setStaticCacheHeaders(w http.ResponseWriter, name string, devMode bool) {
	if devMode {
		w.Header().Set("Cache-Control", "no-cache")
		return
	}
	switch {
	case strings.HasSuffix(name, ".css"):
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	case strings.HasSuffix(name, ".js"),
		strings.HasSuffix(name, ".png"), strings.HasSuffix(name, ".json"):
		w.Header().Set("Cache-Control", "public, max-age=86400")
	}
}
