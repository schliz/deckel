package handler

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"sync"

	"github.com/schliz/deckel/internal/auth"
	"github.com/schliz/deckel/internal/config"
	"github.com/schliz/deckel/internal/ledger"
	"github.com/schliz/deckel/internal/model"
	"github.com/schliz/deckel/internal/render"
	"github.com/schliz/deckel/internal/store"
)

// AppHandler is a handler function that returns an error for centralized error handling.
type AppHandler func(w http.ResponseWriter, r *http.Request) error

// Base holds shared dependencies for all HTTP handlers.
type Base struct {
	Store    *store.Store
	Renderer *render.Renderer
	Config   *config.Config

	bgOnce   sync.Once
	bgCtx    context.Context
	bgCancel context.CancelFunc
	bgWG     sync.WaitGroup
}

func (b *Base) bgInit() {
	b.bgOnce.Do(func() { b.bgCtx, b.bgCancel = context.WithCancel(context.Background()) })
}

// Go runs fn in a background goroutine tracked by the Base. The context passed
// to fn is cancelled when WaitBackground gives up, so tasks should honour it.
// Use this instead of a bare goroutine for work that outlives the request.
func (b *Base) Go(fn func(ctx context.Context)) {
	b.bgInit()
	b.bgWG.Add(1)
	go func() {
		defer b.bgWG.Done()
		fn(b.bgCtx)
	}()
}

// WaitBackground waits for tasks started with Go. If ctx ends first, the
// tasks' context is cancelled, ctx.Err() is returned, and the tasks are given
// no further time.
func (b *Base) WaitBackground(ctx context.Context) error {
	b.bgInit()
	done := make(chan struct{})
	go func() { b.bgWG.Wait(); close(done) }()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		b.bgCancel()
		return ctx.Err()
	}
}

// Ledger returns the booking service backed by the store.
func (b *Base) Ledger() *ledger.Service { return ledger.New(b.Store) }

// CategoryWithItems groups a category with its active items. It's used
// across the menu, kiosk, and admin-menu views.
type CategoryWithItems struct {
	Category model.Category
	Items    []model.Item
}

// NotFoundError indicates a resource was not found.
type NotFoundError struct {
	Message string
}

func (e *NotFoundError) Error() string {
	if e.Message != "" {
		return e.Message
	}
	return "not found"
}

// ForbiddenError indicates the user does not have permission.
type ForbiddenError struct {
	Message string
}

func (e *ForbiddenError) Error() string {
	if e.Message != "" {
		return e.Message
	}
	return "forbidden"
}

// ValidationError indicates invalid user input.
type ValidationError struct {
	Message string
}

func (e *ValidationError) Error() string {
	if e.Message != "" {
		return e.Message
	}
	return "invalid input"
}

// Wrap converts an AppHandler into a standard http.HandlerFunc.
// If the handler returns an error, it is mapped to an appropriate HTTP response.
func (h *Base) Wrap(fn AppHandler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if err := fn(w, r); err != nil {
			h.handleError(w, r, err)
		}
	}
}

// handleError maps error types to HTTP status codes and renders an appropriate response.
//
// Headers (Content-Type and, for HTMX, HX-Reswap: none) are set before
// WriteHeader, since later changes are ignored. HTMX clients are configured to
// swap 4xx/5xx responses; with Reswap "none" only the out-of-band toast is
// applied and the page stays as it is.
func (h *Base) handleError(w http.ResponseWriter, r *http.Request, err error) {
	code := http.StatusInternalServerError
	msg := "Interner Serverfehler"
	title := "Interner Fehler"

	var notFound *NotFoundError
	var forbidden *ForbiddenError
	var validation *ValidationError
	var ledgerErr *ledger.Error

	switch {
	case errors.As(err, &notFound):
		code, msg, title = http.StatusNotFound, notFound.Error(), "Seite nicht gefunden"
	case errors.As(err, &forbidden):
		code, msg, title = http.StatusForbidden, forbidden.Error(), "Zugriff verweigert"
	case errors.As(err, &validation):
		code, msg, title = http.StatusBadRequest, validation.Error(), "Ungültige Eingabe"
	case errors.As(err, &ledgerErr):
		msg = ledgerErr.Msg
		switch ledgerErr.Kind {
		case ledger.NotFound:
			code, title = http.StatusNotFound, "Nicht gefunden"
		case ledger.Forbidden:
			code, title = http.StatusForbidden, "Zugriff verweigert"
		case ledger.Conflict:
			code, title = http.StatusConflict, "Konflikt"
		default:
			code, title = http.StatusBadRequest, "Ungültige Eingabe"
		}
	case errors.Is(err, store.ErrNotFound):
		code, msg, title = http.StatusNotFound, "Nicht gefunden", "Seite nicht gefunden"
	default:
		slog.Error("request failed", "method", r.Method, "path", r.URL.Path, "error", err)
	}

	h.writeError(w, r, code, title, msg)
}

// writeError renders an error response in the form the client expects.
func (h *Base) writeError(w http.ResponseWriter, r *http.Request, code int, title, msg string) {
	hdr := w.Header()
	hdr.Set("Content-Type", "text/html; charset=utf-8")
	// An event queued by the handler (e.g. closeModal) must not fire for a failed request.
	hdr.Del("HX-Trigger")

	if IsHTMX(r) {
		hdr.Set("HX-Reswap", "none")
		w.WriteHeader(code)
		h.Renderer.Fragment(w, r, "toast", map[string]string{
			"Type":    "error",
			"Message": msg,
		})
		return
	}

	w.WriteHeader(code)
	h.RenderErrorPage(w, r, code, title, msg)
}

// RenderErrorPage renders a styled error page for non-HTMX requests.
func (h *Base) RenderErrorPage(w http.ResponseWriter, r *http.Request, code int, title, message string) {
	data := map[string]any{
		"ErrorCode":    code,
		"ErrorTitle":   title,
		"ErrorMessage": message,
	}
	h.Renderer.Page(w, r, "error", data)
}

// NotFoundHandler returns a handler for unmatched routes.
func (h *Base) NotFoundHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		h.writeError(w, r, http.StatusNotFound, "Seite nicht gefunden", "Die angeforderte Seite wurde nicht gefunden.")
	}
}

// ValidateTextLen validates that s is at most maxLen bytes. Returns a
// ValidationError with the given message if exceeded.
func ValidateTextLen(s string, maxLen int, field string) error {
	if len(s) > maxLen {
		return &ValidationError{Message: fmt.Sprintf("%s darf maximal %d Zeichen lang sein", field, maxLen)}
	}
	return nil
}

// IsHTMX checks if the request was made by HTMX.
func IsHTMX(r *http.Request) bool {
	return r.Header.Get("HX-Request") == "true"
}

// IsLowBalance returns true if the user's balance is below the warning limit.
func IsLowBalance(user *auth.RequestUser, settings *model.Settings) bool {
	if user == nil || settings == nil {
		return false
	}
	return user.Balance < settings.WarningLimit
}
