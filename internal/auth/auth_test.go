package auth

import (
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/schliz/deckel/internal/model"
)

func jwt(payload string) string {
	return "h." + base64.RawURLEncoding.EncodeToString([]byte(payload)) + ".s"
}

func TestParseJWTNames(t *testing.T) {
	tests := []struct {
		name                string
		token               string
		full, given, family string
	}{
		{"all claims", jwt(`{"name":"Ada Lovelace","given_name":"Ada","family_name":"Lovelace"}`), "Ada Lovelace", "Ada", "Lovelace"},
		{"name from parts", jwt(`{"given_name":"Ada","family_name":"Lovelace"}`), "Ada Lovelace", "Ada", "Lovelace"},
		{"trimmed", jwt(`{"name":"  Ada  "}`), "Ada", "", ""},
		{"only given", jwt(`{"given_name":"Ada"}`), "Ada", "Ada", ""},
		{"empty claims", jwt(`{}`), "", "", ""},
		{"not a jwt", "garbage", "", "", ""},
		{"bad base64", "a.!!!.c", "", "", ""},
		{"bad json", jwt(`{`), "", "", ""},
		{"empty", "", "", "", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f, g, fa := parseJWTNames(tt.token)
			if f != tt.full || g != tt.given || fa != tt.family {
				t.Errorf("got (%q,%q,%q), want (%q,%q,%q)", f, g, fa, tt.full, tt.given, tt.family)
			}
		})
	}
}

func TestRequireProxySecret(t *testing.T) {
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusNoContent) })
	tests := []struct {
		name, secret, header string
		want                 int
	}{
		{"match", "s3cret", "s3cret", 204},
		{"missing", "s3cret", "", 401},
		{"wrong", "s3cret", "other", 401},
		{"prefix", "s3cret", "s3cre", 401},
		{"disabled", "", "", 204},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest("GET", "/", nil)
			if tt.header != "" {
				req.Header.Set("X-Proxy-Auth", tt.header)
			}
			req.Header.Set("X-Forwarded-Email", "admin@example.com")
			rec := httptest.NewRecorder()
			RequireProxySecret(tt.secret)(next).ServeHTTP(rec, req)
			if rec.Code != tt.want {
				t.Errorf("status = %d, want %d", rec.Code, tt.want)
			}
		})
	}
}

func TestProfileChanged(t *testing.T) {
	u := &model.User{FullName: "A B", GivenName: "A", FamilyName: "B", IsAdmin: true}
	tests := []struct {
		name                string
		full, given, family string
		admin, kiosk        bool
		want                bool
	}{
		{"same", "A B", "A", "B", true, false, false},
		{"name", "A C", "A", "B", true, false, true},
		{"given", "A B", "X", "B", true, false, true},
		{"admin lost", "A B", "A", "B", false, false, true},
		{"kiosk gained", "A B", "A", "B", true, true, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := profileChanged(u, tt.full, tt.given, tt.family, tt.admin, tt.kiosk); got != tt.want {
				t.Errorf("got %v want %v", got, tt.want)
			}
		})
	}
}
