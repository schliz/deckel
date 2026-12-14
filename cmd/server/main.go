package main

import (
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"

	"github.com/schliz/deckel"
	"github.com/schliz/deckel/internal/config"
	"github.com/schliz/deckel/internal/handler"
	"github.com/schliz/deckel/internal/handler/admin"
	"github.com/schliz/deckel/internal/handler/kiosk"
	"github.com/schliz/deckel/internal/handler/member"
	"github.com/schliz/deckel/internal/handler/shared"
	"github.com/schliz/deckel/internal/jobs"
	"github.com/schliz/deckel/internal/render"
	"github.com/schliz/deckel/internal/router"
	"github.com/schliz/deckel/internal/store"
	"github.com/schliz/deckel/migrations"
)

func main() {
	if len(os.Args) > 1 && os.Args[1] == "healthcheck" {
		os.Exit(healthcheck())
	}
	if err := run(); err != nil {
		slog.Error("fatal", "error", err)
		os.Exit(1)
	}
}

func run() error {
	cfg, err := config.Load(os.Getenv)
	if err != nil {
		return fmt.Errorf("load config: %w", err)
	}
	if cfg.ProxySecretOptedOut() {
		slog.Warn("DECKEL_TRUSTED_PROXY_SECRET is not set: forwarded identity headers are trusted from any client that can reach this server. Only acceptable in development.")
	}

	dbpool, err := pgxpool.New(context.Background(), cfg.DatabaseURL)
	if err != nil {
		return fmt.Errorf("create database pool: %w", err)
	}
	defer dbpool.Close()

	if err := runMigrations(cfg.DatabaseURL); err != nil {
		return fmt.Errorf("run migrations: %w", err)
	}

	s := store.New(dbpool)

	// Embedded assets by default; explicit directories enable hot reload.
	templateFS, staticFS := deckel.Templates(), deckel.Static()
	if cfg.TemplateDir != "" {
		templateFS = os.DirFS(cfg.TemplateDir)
	}
	if cfg.StaticDir != "" {
		staticFS = os.DirFS(cfg.StaticDir)
	}

	// Content-hashed CSS URL for cache busting, served from memory.
	css, err := render.NewCSSAsset(staticFS, "css/styles.css", cfg.DevMode)
	if err != nil {
		return fmt.Errorf("load CSS: %w", err)
	}
	slog.Info("serving CSS", "path", css.Path())

	funcMap := render.FuncMap()
	funcMap["cssFile"] = css.Path
	funcMap["orgName"] = func() string { return cfg.Organization }
	funcMap["appName"] = func() string { return cfg.AppName }

	rndr, err := render.New(templateFS, cfg.DevMode, funcMap)
	if err != nil {
		return fmt.Errorf("initialize renderer: %w", err)
	}
	h := &handler.Base{
		Store:    s,
		Renderer: rndr,
		Config:   cfg,
	}
	sharedH := &shared.Handler{Base: h}
	adminH := &admin.Handler{Base: h}
	kioskH := &kiosk.Handler{Base: h}
	memberH := &member.Handler{Base: h}

	// CSRF secret: prefer a stable, configured secret so tokens survive
	// restarts and are shared across replicas. Fall back to a random
	// per-process secret (invalidates open tabs on every restart).
	var csrfSecret []byte
	if cfg.InsecureCookies {
		slog.Warn("DECKEL_INSECURE_COOKIES=true: the CSRF cookie is sent without the Secure flag. Only for previews over plain HTTP.")
	}
	if cfg.CSRFSecret != "" {
		csrfSecret = []byte(cfg.CSRFSecret)
	} else {
		slog.Warn("DECKEL_CSRF_SECRET not set; using a random per-process CSRF secret. Restarts and multi-replica deployments will invalidate open tabs.")
		csrfSecret = make([]byte, 32)
		if _, err := rand.Read(csrfSecret); err != nil {
			return fmt.Errorf("generate CSRF secret: %w", err)
		}
	}

	mux := router.New(router.Deps{
		Base:            h,
		Admin:           adminH,
		Kiosk:           kioskH,
		Member:          memberH,
		Shared:          sharedH,
		Store:           s,
		DBPool:          dbpool,
		Config:          cfg,
		CSRFSecret:      csrfSecret,
		InsecureCookies: cfg.InsecureCookies,
		StaticFS:        staticFS,
		CSS:             css,
	})

	srv := &http.Server{
		Addr:              cfg.ListenAddr,
		Handler:           mux,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      60 * time.Second,
		IdleTimeout:       120 * time.Second,
	}

	// Background jobs (auto-anonymization, scheduled reminders, statements).
	jobsCtx, cancelJobs := context.WithCancel(context.Background())
	defer cancelJobs()
	var jobsWG sync.WaitGroup
	jobsWG.Add(1)
	go func() {
		defer jobsWG.Done()
		jobs.New(s, cfg.Organization).Run(jobsCtx)
	}()

	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGTERM, syscall.SIGINT)

	serveErr := make(chan error, 1)
	go func() {
		slog.Info("schliz/deckel starting", "addr", cfg.ListenAddr)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			serveErr <- err
		}
	}()

	select {
	case err := <-serveErr:
		cancelJobs()
		jobsWG.Wait()
		return fmt.Errorf("server error: %w", err)
	case sig := <-quit:
		slog.Info("received signal, shutting down", "signal", sig.String())
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	// Stop the scheduler (a running job observes the cancellation) while the
	// HTTP server drains; then wait for in-flight async work (reminder mails),
	// all bounded by the shutdown deadline.
	cancelJobs()
	shutdownErr := srv.Shutdown(ctx)

	jobsDone := make(chan struct{})
	go func() { jobsWG.Wait(); close(jobsDone) }()
	select {
	case <-jobsDone:
	case <-ctx.Done():
		slog.Warn("shutdown deadline reached while background jobs were running")
	}
	if err := h.WaitBackground(ctx); err != nil {
		slog.Warn("shutdown deadline reached while background tasks were running")
	}
	if shutdownErr != nil {
		return fmt.Errorf("server shutdown: %w", shutdownErr)
	}
	slog.Info("server stopped gracefully")
	return nil
}

func runMigrations(databaseURL string) error {
	db, err := sql.Open("pgx", databaseURL)
	if err != nil {
		return err
	}
	defer db.Close()

	goose.SetBaseFS(migrations.FS)

	if err := goose.SetDialect("postgres"); err != nil {
		return err
	}

	if err := goose.Up(db, "."); err != nil {
		return err
	}

	slog.Info("migrations applied successfully")
	return nil
}

// healthcheck probes /healthz on the local listener; it lets distroless
// images (no curl/wget) define a container HEALTHCHECK. Returns the exit code.
func healthcheck() int {
	addr := os.Getenv("DECKEL_LISTEN_ADDR")
	if addr == "" {
		addr = ":8080"
	}
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		fmt.Fprintln(os.Stderr, "healthcheck: bad DECKEL_LISTEN_ADDR:", err)
		return 1
	}
	if host == "" || host == "0.0.0.0" || host == "::" {
		host = "127.0.0.1"
	}
	client := &http.Client{Timeout: 5 * time.Second}
	resp, err := client.Get("http://" + net.JoinHostPort(host, port) + "/healthz")
	if err != nil {
		fmt.Fprintln(os.Stderr, "healthcheck:", err)
		return 1
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		fmt.Fprintln(os.Stderr, "healthcheck: status", resp.Status)
		return 1
	}
	return 0
}
