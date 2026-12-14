package config

import (
	"errors"
	"fmt"
	"strings"
)

// Config holds all application configuration values.
type Config struct {
	DatabaseURL string
	ListenAddr  string
	DevMode     bool
	AdminGroup  string
	KioskGroup  string
	// StaticDir and TemplateDir are optional overrides. When empty (the
	// default) the assets embedded in the binary are used; when set, files are
	// read from disk (development hot reload).
	StaticDir    string
	TemplateDir  string
	Organization string
	AppName      string
	// TrustedProxySecret is compared against the X-Proxy-Auth request header.
	TrustedProxySecret string
	// AllowNoProxySecret explicitly opts out of the proxy secret requirement.
	AllowNoProxySecret bool
	CSRFSecret         string
	// InsecureCookies drops the Secure flag from the app's own cookies (the
	// CSRF cookie) for previews served over plain HTTP. Browsers discard
	// Secure cookies on http:// origins other than localhost.
	InsecureCookies bool
}

// Load reads configuration from environment variables and returns a Config.
// Returns an error if required variables are missing or the combination of
// settings is insecure.
func Load(getenv func(string) string) (*Config, error) {
	cfg := &Config{
		DatabaseURL:        getenv("DECKEL_DATABASE_URL"),
		ListenAddr:         orDefault(getenv("DECKEL_LISTEN_ADDR"), ":8080"),
		DevMode:            isTrue(getenv("DECKEL_DEV_MODE")),
		AdminGroup:         orDefault(getenv("DECKEL_ADMIN_GROUP"), "admin"),
		KioskGroup:         orDefault(getenv("DECKEL_KIOSK_GROUP"), "kiosk"),
		StaticDir:          getenv("DECKEL_STATIC_DIR"),
		TemplateDir:        getenv("DECKEL_TEMPLATE_DIR"),
		Organization:       orDefault(getenv("DECKEL_ORGANIZATION"), "K4-Bar"),
		AppName:            orDefault(getenv("DECKEL_APP_NAME"), "Deckel"),
		TrustedProxySecret: getenv("DECKEL_TRUSTED_PROXY_SECRET"),
		AllowNoProxySecret: isTrue(getenv("DECKEL_ALLOW_NO_PROXY_SECRET")),
		CSRFSecret:         getenv("DECKEL_CSRF_SECRET"),
		InsecureCookies:    isTrue(getenv("DECKEL_INSECURE_COOKIES")),
	}
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	return cfg, nil
}

// Validate checks required settings and insecure combinations.
func (c *Config) Validate() error {
	var errs []error
	if c.DatabaseURL == "" {
		errs = append(errs, errors.New("DECKEL_DATABASE_URL environment variable is required"))
	}
	if c.TrustedProxySecret == "" && !c.DevMode && !c.AllowNoProxySecret {
		errs = append(errs, fmt.Errorf("DECKEL_TRUSTED_PROXY_SECRET is required: without it anyone who can reach the app directly can impersonate any user via forwarded headers. "+
			"Set it (and have the reverse proxy send it as X-Proxy-Auth), or set DECKEL_DEV_MODE=true / DECKEL_ALLOW_NO_PROXY_SECRET=true to opt out"))
	}
	return errors.Join(errs...)
}

// ProxySecretOptedOut reports whether the app runs without a proxy secret.
func (c *Config) ProxySecretOptedOut() bool {
	return c.TrustedProxySecret == ""
}

func isTrue(v string) bool { return strings.EqualFold(strings.TrimSpace(v), "true") }

func orDefault(v, def string) string {
	if v != "" {
		return v
	}
	return def
}
