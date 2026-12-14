package router

import (
	"io/fs"
	"net/http"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/schliz/deckel/internal/auth"
	"github.com/schliz/deckel/internal/config"
	"github.com/schliz/deckel/internal/handler"
	"github.com/schliz/deckel/internal/handler/admin"
	"github.com/schliz/deckel/internal/handler/kiosk"
	"github.com/schliz/deckel/internal/handler/member"
	"github.com/schliz/deckel/internal/handler/shared"
	"github.com/schliz/deckel/internal/middleware"
	"github.com/schliz/deckel/internal/render"
	"github.com/schliz/deckel/internal/store"
)

// Deps bundles everything the router needs to wire HTTP routes.
type Deps struct {
	Base       *handler.Base
	Admin      *admin.Handler
	Kiosk      *kiosk.Handler
	Member     *member.Handler
	Shared     *shared.Handler
	Store      *store.Store
	DBPool     *pgxpool.Pool
	Config     *config.Config
	CSRFSecret []byte
	// InsecureCookies drops the Secure flag from the CSRF cookie (plain-HTTP previews).
	InsecureCookies bool
	// StaticFS is rooted at the static directory (css/, js/, ...).
	StaticFS fs.FS
	// CSS serves the content-hashed stylesheet from memory (may be nil in tests).
	CSS *render.CSSAsset
}

// New builds the application's HTTP mux with middleware chains and all
// route registrations. The returned handler is ready to serve.
func New(d Deps) http.Handler {
	cssPath := func() string { return "/static/css/styles.css" }
	if d.CSS != nil {
		cssPath = d.CSS.Path
	}

	// base: authenticated routes.
	base := middleware.Chain(
		auth.Middleware(d.Store, auth.Options{
			AdminGroup:  d.Config.AdminGroup,
			KioskGroup:  d.Config.KioskGroup,
			OrgName:     d.Config.Organization,
			AppName:     d.Config.AppName,
			ProxySecret: d.Config.TrustedProxySecret,
			CSSPath:     cssPath,
		}),
	)
	withCSRF := middleware.Chain(base, middleware.CSRF(d.CSRFSecret, d.InsecureCookies))

	mux := http.NewServeMux()

	registerStatic(mux, d)
	registerShared(mux, d.Base, d.Shared, base)
	RegisterMember(mux, d.Member, withCSRF)
	RegisterKiosk(mux, d.Kiosk, withCSRF)
	RegisterAdmin(mux, d.Admin, withCSRF)

	// Global chain: applies to every response, static files included.
	return middleware.Chain(
		middleware.SecurityHeaders(),
		middleware.RequestID(),
		middleware.Logging(),
		middleware.Recovery(),
		middleware.BodyLimit(middleware.MaxBodyBytes),
	)(mux)
}
