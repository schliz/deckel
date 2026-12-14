package config

import (
	"strings"
	"testing"
)

func env(m map[string]string) func(string) string { return func(k string) string { return m[k] } }

func TestLoad(t *testing.T) {
	tests := []struct {
		name    string
		env     map[string]string
		wantErr string
		check   func(*testing.T, *Config)
	}{
		{"missing db", map[string]string{"DECKEL_DEV_MODE": "true"}, "DECKEL_DATABASE_URL", nil},
		{"missing secret", map[string]string{"DECKEL_DATABASE_URL": "x"}, "DECKEL_TRUSTED_PROXY_SECRET", nil},
		{"secret set", map[string]string{"DECKEL_DATABASE_URL": "x", "DECKEL_TRUSTED_PROXY_SECRET": "s"}, "", func(t *testing.T, c *Config) {
			if c.ProxySecretOptedOut() || c.ListenAddr != ":8080" || c.StaticDir != "" || c.TemplateDir != "" {
				t.Errorf("%+v", c)
			}
		}},
		{"dev mode opt-out", map[string]string{"DECKEL_DATABASE_URL": "x", "DECKEL_DEV_MODE": "TRUE"}, "", func(t *testing.T, c *Config) {
			if !c.DevMode || !c.ProxySecretOptedOut() {
				t.Errorf("%+v", c)
			}
		}},
		{"explicit opt-out", map[string]string{"DECKEL_DATABASE_URL": "x", "DECKEL_ALLOW_NO_PROXY_SECRET": "true"}, "", nil},
		{"opt-out false", map[string]string{"DECKEL_DATABASE_URL": "x", "DECKEL_ALLOW_NO_PROXY_SECRET": "false"}, "DECKEL_TRUSTED_PROXY_SECRET", nil},
		{"dir overrides", map[string]string{"DECKEL_DATABASE_URL": "x", "DECKEL_DEV_MODE": "true", "DECKEL_STATIC_DIR": "/s", "DECKEL_TEMPLATE_DIR": "/t"}, "", func(t *testing.T, c *Config) {
			if c.StaticDir != "/s" || c.TemplateDir != "/t" {
				t.Errorf("%+v", c)
			}
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg, err := Load(env(tt.env))
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("err = %v, want %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if tt.check != nil {
				tt.check(t, cfg)
			}
		})
	}
}
