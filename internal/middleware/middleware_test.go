package middleware

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

var ok = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusNoContent) })

func TestCSRF(t *testing.T) {
	secret := []byte("test-secret")
	mw := CSRF(secret, false)(ok)

	// Obtain a valid cookie + token via a GET.
	rec := httptest.NewRecorder()
	mw.ServeHTTP(rec, httptest.NewRequest("GET", "/", nil))
	cookies := rec.Result().Cookies()
	if len(cookies) != 1 || cookies[0].Name != "_csrf" {
		t.Fatalf("cookies = %v", cookies)
	}
	cookie := cookies[0]
	token, valid := validateSignedToken(cookie.Value, secret)
	if !valid {
		t.Fatal("issued cookie does not validate")
	}
	forged := &http.Cookie{Name: "_csrf", Value: token + ".deadbeef"}

	tests := []struct {
		name   string
		method string
		cookie *http.Cookie
		header string
		want   int
	}{
		{"GET needs no token", "GET", nil, "", 204},
		{"POST valid", "POST", cookie, token, 204},
		{"DELETE valid", "DELETE", cookie, token, 204},
		{"POST missing header", "POST", cookie, "", 403},
		{"POST wrong header", "POST", cookie, token + "x", 403},
		{"POST no cookie", "POST", nil, token, 403},
		{"POST forged cookie", "POST", forged, token, 403},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest(tt.method, "/", nil)
			if tt.cookie != nil {
				req.AddCookie(tt.cookie)
			}
			if tt.header != "" {
				req.Header.Set("X-CSRF-Token", tt.header)
			}
			rec := httptest.NewRecorder()
			mw.ServeHTTP(rec, req)
			if rec.Code != tt.want {
				t.Errorf("status = %d, want %d", rec.Code, tt.want)
			}
		})
	}
}

func TestCSRFTokenInContext(t *testing.T) {
	var got string
	h := CSRF([]byte("s"), false)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = CSRFTokenFromContext(r.Context())
	}))
	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", "/", nil))
	if len(got) != 64 {
		t.Errorf("token = %q", got)
	}
}

func TestSecurityHeaders(t *testing.T) {
	tests := []struct {
		name     string
		prep     func(*http.Request)
		wantHSTS bool
	}{
		{"plain http", func(*http.Request) {}, false},
		{"forwarded https", func(r *http.Request) { r.Header.Set("X-Forwarded-Proto", "https") }, true},
		{"forwarded http", func(r *http.Request) { r.Header.Set("X-Forwarded-Proto", "http") }, false},
		{"forwarded list", func(r *http.Request) { r.Header.Set("X-Forwarded-Proto", "https, http") }, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest("GET", "/static/x.css", nil)
			tt.prep(req)
			rec := httptest.NewRecorder()
			SecurityHeaders()(ok).ServeHTTP(rec, req)
			h := rec.Header()
			csp := h.Get("Content-Security-Policy")
			for _, want := range []string{"default-src 'self'", "script-src 'self'", "frame-ancestors 'none'", "object-src 'none'", "base-uri 'none'"} {
				if !strings.Contains(csp, want) {
					t.Errorf("CSP lacks %q: %s", want, csp)
				}
			}
			if strings.Contains(csp, "script-src 'self' 'unsafe") {
				t.Error("script-src must not allow unsafe sources")
			}
			for k, v := range map[string]string{
				"X-Content-Type-Options":     "nosniff",
				"Referrer-Policy":            "same-origin",
				"Cross-Origin-Opener-Policy": "same-origin",
			} {
				if h.Get(k) != v {
					t.Errorf("%s = %q, want %q", k, h.Get(k), v)
				}
			}
			if h.Get("Permissions-Policy") == "" {
				t.Error("missing Permissions-Policy")
			}
			if got := h.Get("Strict-Transport-Security") != ""; got != tt.wantHSTS {
				t.Errorf("HSTS present = %v, want %v", got, tt.wantHSTS)
			}
		})
	}
}

func TestRequestID(t *testing.T) {
	tests := []struct {
		name     string
		incoming string
		reuse    bool
	}{
		{"none", "", false},
		{"safe", "abc-123_DEF.456", true},
		{"too short", "abc", false},
		{"injection", "abcdefgh\r\nX: y", false},
		{"unsafe chars", "abcdefgh<script>", false},
		{"too long", strings.Repeat("a", 65), false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var inCtx string
			h := RequestID()(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				inCtx = RequestIDFromContext(r.Context())
			}))
			req := httptest.NewRequest("GET", "/", nil)
			if tt.incoming != "" {
				req.Header["X-Request-Id"] = []string{tt.incoming}
			}
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			got := rec.Header().Get("X-Request-ID")
			if got == "" || got != inCtx {
				t.Fatalf("header %q ctx %q", got, inCtx)
			}
			if (got == tt.incoming) != tt.reuse {
				t.Errorf("reused = %v, want %v (got %q)", got == tt.incoming, tt.reuse, got)
			}
		})
	}
}

func TestUserIDHolder(t *testing.T) {
	h := RequestID()(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		SetUserID(r.Context(), 42)
		if RequestInfoFromContext(r.Context()).UserID() != 42 {
			t.Error("user id not recorded")
		}
	}))
	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", "/", nil))
	SetUserID(httptest.NewRequest("GET", "/", nil).Context(), 1) // no holder: must not panic
}

func TestBodyLimit(t *testing.T) {
	h := BodyLimit(10)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		buf := make([]byte, 100)
		n, err := r.Body.Read(buf)
		for err == nil {
			var m int
			m, err = r.Body.Read(buf[n:])
			n += m
		}
		if err.Error() == "EOF" {
			w.WriteHeader(200)
			return
		}
		w.WriteHeader(http.StatusRequestEntityTooLarge)
	}))
	for body, want := range map[string]int{"short": 200, strings.Repeat("x", 50): 413} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest("POST", "/", strings.NewReader(body)))
		if rec.Code != want {
			t.Errorf("len %d: status %d, want %d", len(body), rec.Code, want)
		}
	}
}

func TestStatusWriterUnwrap(t *testing.T) {
	rec := httptest.NewRecorder()
	sw := &statusWriter{ResponseWriter: rec}
	if err := http.NewResponseController(sw).Flush(); err != nil {
		t.Errorf("flush through Unwrap: %v", err)
	}
}

func TestCSRFCookieSecureFlag(t *testing.T) {
	for _, tc := range []struct {
		insecure, wantSecure bool
	}{{false, true}, {true, false}} {
		rec := httptest.NewRecorder()
		CSRF([]byte("s"), tc.insecure)(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {})).
			ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
		cookies := rec.Result().Cookies()
		if len(cookies) != 1 || cookies[0].Name != "_csrf" {
			t.Fatalf("insecure=%v: want one _csrf cookie, got %v", tc.insecure, cookies)
		}
		if cookies[0].Secure != tc.wantSecure {
			t.Errorf("insecure=%v: Secure=%v, want %v", tc.insecure, cookies[0].Secure, tc.wantSecure)
		}
	}
}
