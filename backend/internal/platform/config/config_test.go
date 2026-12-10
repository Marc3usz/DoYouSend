package config

import (
	"strings"
	"testing"
)

// setEnv sets every variable Load reads. An empty value counts as unset for
// Load, so a test never depends on the developer's shell environment.
func setEnv(t *testing.T, vars map[string]string) {
	t.Helper()
	for _, key := range []string{"APP_ENV", "API_PORT", "DATABASE_URL", "DRY_RUN", "SESSION_COOKIE_SECURE"} {
		t.Setenv(key, vars[key])
	}
}

func TestLoad(t *testing.T) {
	tests := []struct {
		name string
		env  map[string]string
		want Config
	}{
		{
			"development defaults are safe",
			map[string]string{},
			Config{AppEnv: "development", APIPort: "8080", DryRun: true, SessionCookieSecure: false},
		},
		{
			"production defaults to a Secure cookie",
			map[string]string{"APP_ENV": "production"},
			Config{AppEnv: "production", APIPort: "8080", DryRun: true, SessionCookieSecure: true},
		},
		{
			"any non-development environment defaults to a Secure cookie",
			map[string]string{"APP_ENV": "staging"},
			Config{AppEnv: "staging", APIPort: "8080", DryRun: true, SessionCookieSecure: true},
		},
		{
			"cookie Secure can be forced off explicitly",
			map[string]string{"APP_ENV": "production", "SESSION_COOKIE_SECURE": "false"},
			Config{AppEnv: "production", APIPort: "8080", DryRun: true, SessionCookieSecure: false},
		},
		{
			"cookie Secure can be forced on in development",
			map[string]string{"SESSION_COOKIE_SECURE": "true"},
			Config{AppEnv: "development", APIPort: "8080", DryRun: true, SessionCookieSecure: true},
		},
		{
			"DRY_RUN can be turned off explicitly",
			map[string]string{"DRY_RUN": "false"},
			Config{AppEnv: "development", APIPort: "8080", DryRun: false},
		},
		{
			"port and database URL are passed through",
			map[string]string{"API_PORT": "9090", "DATABASE_URL": "postgres://db.example.test/app"},
			Config{AppEnv: "development", APIPort: "9090", DatabaseURL: "postgres://db.example.test/app", DryRun: true},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			setEnv(t, tt.env)

			got, err := Load()

			if err != nil {
				t.Fatalf("Load() error = %v", err)
			}
			if got != tt.want {
				t.Errorf("Load() = %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestLoadRejectsUnparsableBooleans(t *testing.T) {
	tests := []struct {
		name    string
		env     map[string]string
		wantMsg string
	}{
		{"DRY_RUN", map[string]string{"DRY_RUN": "maybe"}, "DRY_RUN"},
		{"SESSION_COOKIE_SECURE", map[string]string{"SESSION_COOKIE_SECURE": "sometimes"}, "SESSION_COOKIE_SECURE"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			setEnv(t, tt.env)

			got, err := Load()

			if err == nil || !strings.Contains(err.Error(), tt.wantMsg) {
				t.Fatalf("Load() error = %v, want one naming %s", err, tt.wantMsg)
			}
			if got != (Config{}) {
				t.Errorf("Load() = %+v on error, want the zero Config", got)
			}
		})
	}
}

// A typo in DRY_RUN must never silently switch real sending on.
func TestLoadNeverTurnsDryRunOffByAccident(t *testing.T) {
	for _, value := range []string{"", "flase", "no-thanks", "off "} {
		t.Run(value, func(t *testing.T) {
			setEnv(t, map[string]string{"DRY_RUN": value})

			cfg, err := Load()

			if err == nil && !cfg.DryRun {
				t.Errorf("DRY_RUN=%q disabled dry run without an explicit false", value)
			}
		})
	}
}
