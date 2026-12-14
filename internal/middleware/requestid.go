package middleware

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"net/http"
	"regexp"
	"sync/atomic"
)

var safeRequestID = regexp.MustCompile(`^[A-Za-z0-9._-]{8,64}$`)

// RequestInfo is a mutable per-request holder, shared through the context so
// that later middleware (auth) can enrich what the access log reports.
type RequestInfo struct {
	RequestID string
	userID    atomic.Int64
}

type requestInfoKey struct{}

// SetUserID records the authenticated user's ID for the access log.
func SetUserID(ctx context.Context, id int64) {
	if info := RequestInfoFromContext(ctx); info != nil {
		info.userID.Store(id)
	}
}

// UserID returns the recorded user ID (0 if none).
func (i *RequestInfo) UserID() int64 { return i.userID.Load() }

// RequestInfoFromContext returns the per-request holder, or nil.
func RequestInfoFromContext(ctx context.Context) *RequestInfo {
	info, _ := ctx.Value(requestInfoKey{}).(*RequestInfo)
	return info
}

// RequestIDFromContext returns the request ID, or "".
func RequestIDFromContext(ctx context.Context) string {
	if info := RequestInfoFromContext(ctx); info != nil {
		return info.RequestID
	}
	return ""
}

// RequestID reuses an incoming X-Request-ID if it matches a safe pattern,
// otherwise generates one, and echoes it in the response.
func RequestID() Middleware {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			id := r.Header.Get("X-Request-ID")
			if !safeRequestID.MatchString(id) {
				id = newRequestID()
			}
			w.Header().Set("X-Request-ID", id)
			ctx := context.WithValue(r.Context(), requestInfoKey{}, &RequestInfo{RequestID: id})
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}

func newRequestID() string {
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		panic("requestid: " + err.Error())
	}
	return hex.EncodeToString(b)
}
