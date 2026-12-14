package auth

import (
	"context"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"log/slog"
	"net/http"
	"slices"
	"strings"

	"github.com/schliz/deckel/internal/middleware"
	"github.com/schliz/deckel/internal/model"
	"github.com/schliz/deckel/internal/store"
)

// Options configures Middleware.
type Options struct {
	AdminGroup string
	KioskGroup string
	OrgName    string
	AppName    string
	// ProxySecret, if non-empty, must match the X-Proxy-Auth request header.
	ProxySecret string
	// CSSPath returns the URL of the stylesheet for the deactivated-user page.
	CSSPath func() string
}

// RequireProxySecret rejects requests whose X-Proxy-Auth header does not match
// secret (constant-time comparison). With an empty secret it is a no-op.
func RequireProxySecret(secret string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		if secret == "" {
			return next
		}
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			got := r.Header.Get("X-Proxy-Auth")
			if subtle.ConstantTimeCompare([]byte(got), []byte(secret)) != 1 {
				http.Error(w, "Unauthorized", http.StatusUnauthorized)
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

// Middleware returns HTTP middleware that extracts the authenticated user from
// oauth2-proxy forwarded headers, enriches with DB data, and stores in context.
//
// Forwarded headers are only trusted if the request carries the proxy secret
// (see RequireProxySecret). Users are identified by the OIDC subject
// (X-Forwarded-User) when present, with the email as fallback and as the
// binding key for rows that have no subject yet.
func Middleware(s *store.Store, opts Options) func(http.Handler) http.Handler {
	secret := RequireProxySecret(opts.ProxySecret)
	return func(next http.Handler) http.Handler {
		return secret(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			email := r.Header.Get("X-Forwarded-Email")
			if email == "" {
				if r.Header.Get("HX-Request") == "true" {
					w.Header().Set("HX-Redirect", "/")
					w.WriteHeader(http.StatusUnauthorized)
					return
				}
				http.Error(w, "Unauthorized", http.StatusUnauthorized)
				return
			}
			subject := strings.TrimSpace(r.Header.Get("X-Forwarded-User"))

			var groups []string
			if gh := r.Header.Get("X-Forwarded-Groups"); gh != "" {
				for _, g := range strings.Split(gh, ",") {
					if trimmed := strings.TrimSpace(g); trimmed != "" {
						groups = append(groups, trimmed)
					}
				}
			}
			isAdmin := slices.Contains(groups, opts.AdminGroup)
			isKiosk := slices.Contains(groups, opts.KioskGroup)

			// Extract name claims from JWT access token
			var fullName, givenName, familyName string
			if token := r.Header.Get("X-Forwarded-Access-Token"); token != "" {
				fullName, givenName, familyName = parseJWTNames(token)
			}

			ctx := r.Context()
			db := s.DB()

			user, err := resolveUser(ctx, db, subject, email, fullName, givenName, familyName, isAdmin, isKiosk)
			if err != nil {
				if errors.Is(err, errIdentityConflict) {
					http.Error(w, "Forbidden", http.StatusForbidden)
					return
				}
				slog.Error("auth: failed to resolve user", "email", email, "error", err,
					"request_id", middleware.RequestIDFromContext(ctx))
				http.Error(w, "Internal Server Error", http.StatusInternalServerError)
				return
			}
			middleware.SetUserID(ctx, user.ID)

			balance, err := store.GetUserBalance(ctx, db, user.ID)
			if err != nil {
				slog.Error("auth: failed to get user balance", "user_id", user.ID, "error", err)
				// Non-fatal: balance stays 0
			}

			reqUser := &RequestUser{
				Email:                 user.Email,
				FullName:              user.FullName,
				GivenName:             user.GivenName,
				FamilyName:            user.FamilyName,
				Groups:                groups,
				IsAdmin:               isAdmin,
				IsKiosk:               isKiosk,
				ID:                    user.ID,
				Balance:               balance,
				IsBarteamer:           user.IsBarteamer,
				IsActive:              user.IsActive,
				SpendingLimitDisabled: user.SpendingLimitDisabled,
				CreatedAt:             user.CreatedAt,
			}

			// Block deactivated users
			if !reqUser.IsActive {
				cssPath := "/static/css/styles.css"
				if opts.CSSPath != nil {
					cssPath = opts.CSSPath()
				}
				w.Header().Set("Content-Type", "text/html; charset=utf-8")
				w.WriteHeader(http.StatusForbidden)
				fmt.Fprintf(w, deactivatedPageHTML, html.EscapeString(opts.OrgName), html.EscapeString(opts.AppName), html.EscapeString(cssPath))
				return
			}

			next.ServeHTTP(w, r.WithContext(contextWithUser(ctx, reqUser)))
		}))
	}
}

// errIdentityConflict marks an email whose row is bound to a different subject.
var errIdentityConflict = errors.New("identity conflict")

// resolveUser finds (or creates) the user row for the request identity and
// writes the profile back only when something changed.
func resolveUser(ctx context.Context, db store.DBTX, subject, email, fullName, givenName, familyName string, isAdmin, isKiosk bool) (*model.User, error) {
	var user *model.User
	var err error

	if subject != "" {
		user, err = store.GetUserBySubject(ctx, db, subject)
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			return nil, err
		}
		if user != nil && user.Email != email {
			// Email changed at the IdP; follow it.
			switch err := store.UpdateUserEmail(ctx, db, user.ID, email); {
			case err == nil:
				user.Email = email
			case errors.Is(err, store.ErrEmailTaken):
				slog.Error("auth: email of subject belongs to another user; keeping old email",
					"user_id", user.ID, "new_email", email)
			default:
				return nil, err
			}
		}
	}

	if user == nil {
		var boundSubject string
		user, boundSubject, err = store.GetUserIdentityByEmail(ctx, db, email)
		switch {
		case err == nil:
			if subject != "" {
				if boundSubject != "" && boundSubject != subject {
					slog.Error("auth: email belongs to a user bound to a different subject; refusing",
						"user_id", user.ID, "email", email)
					return nil, errIdentityConflict
				}
				if boundSubject == "" {
					if err := store.BindUserSubject(ctx, db, user.ID, subject); err != nil {
						return nil, err
					}
				}
			}
		case errors.Is(err, store.ErrNotFound):
			user, err = store.CreateUser(ctx, db, &model.User{
				Email:      email,
				FullName:   fullName,
				GivenName:  givenName,
				FamilyName: familyName,
				IsAdmin:    isAdmin,
				IsKiosk:    isKiosk,
				IsActive:   true,
			})
			if err != nil {
				return nil, err
			}
			if subject != "" {
				if err := store.BindUserSubject(ctx, db, user.ID, subject); err != nil {
					return nil, err
				}
			}
			return user, nil
		default:
			return nil, err
		}
	}

	// The access token may be absent (or unparsable) on some requests;
	// don't let that wipe out previously stored names.
	if fullName == "" && givenName == "" && familyName == "" {
		fullName, givenName, familyName = user.FullName, user.GivenName, user.FamilyName
	}
	if profileChanged(user, fullName, givenName, familyName, isAdmin, isKiosk) {
		if err := store.UpdateUserProfile(ctx, db, user.ID, fullName, givenName, familyName, isAdmin, isKiosk); err != nil {
			slog.Error("auth: failed to update user profile", "user_id", user.ID, "error", err)
			// Non-fatal: continue with existing data
		} else {
			user.FullName, user.GivenName, user.FamilyName = fullName, givenName, familyName
			user.IsAdmin, user.IsKiosk = isAdmin, isKiosk
		}
	}
	return user, nil
}

// profileChanged reports whether the stored profile differs from the
// identity-provider view, so the row is only written when needed.
func profileChanged(u *model.User, fullName, givenName, familyName string, isAdmin, isKiosk bool) bool {
	return u.FullName != fullName || u.GivenName != givenName || u.FamilyName != familyName ||
		u.IsAdmin != isAdmin || u.IsKiosk != isKiosk
}

// deactivatedPageHTML is the full HTML page shown to deactivated users.
// It contains three %s verbs: organization name, app name and CSS path.
const deactivatedPageHTML = `<!DOCTYPE html>
<html lang="de" data-theme="night">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>Konto deaktiviert - %s %s</title>
<link rel="stylesheet" href="%s">
</head>
<body class="min-h-screen flex items-center justify-center bg-base-200">
<div class="card bg-base-100 shadow-xl max-w-md mx-auto">
<div class="card-body text-center">
<h1 class="card-title justify-center text-2xl">Konto deaktiviert</h1>
<p class="py-4">Dein Konto ist deaktiviert. Bitte wende dich an einen Admin.</p>
</div>
</div>
</body>
</html>`

// parseJWTNames extracts name, given_name, family_name from a JWT's payload.
// It base64-decodes the payload segment without verifying the signature.
func parseJWTNames(token string) (fullName, givenName, familyName string) {
	parts := strings.Split(token, ".")
	if len(parts) < 2 {
		return
	}

	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return
	}

	var claims struct {
		Name       string `json:"name"`
		GivenName  string `json:"given_name"`
		FamilyName string `json:"family_name"`
	}
	if err := json.Unmarshal(payload, &claims); err != nil {
		return
	}

	fullName = strings.TrimSpace(claims.Name)
	if fullName == "" {
		fullName = strings.TrimSpace(claims.GivenName + " " + claims.FamilyName)
	}

	return fullName, claims.GivenName, claims.FamilyName
}
