package config

import (
	"os"
	"strings"
	"testing"
	"time"
)

// clearRunwispEnv unsets every RUNWISP_* variable so default-asserting tests
// are hermetic regardless of what the surrounding process exports (a developer
// shell may export RUNWISP_LOG_LEVEL etc.). t.Setenv registers the restore;
// os.Unsetenv removes the value for the duration of the test. It then sets
// RUNWISP_DATABASE_URL, which Load requires.
func clearRunwispEnv(t *testing.T) {
	t.Helper()
	for _, kv := range os.Environ() {
		k, _, _ := strings.Cut(kv, "=")
		if strings.HasPrefix(k, "RUNWISP_") {
			t.Setenv(k, "")
			os.Unsetenv(k)
		}
	}
	t.Setenv("RUNWISP_DATABASE_URL", testDatabaseURL)
}

const testDatabaseURL = "postgres://station@db.internal/station"

func TestLoadRequiresDatabaseURL(t *testing.T) {
	clearRunwispEnv(t)
	t.Setenv("RUNWISP_AUTH_SECRET_KEY", "test-secret-for-defaults-0123456789abcdef")
	t.Setenv("RUNWISP_DATABASE_URL", "")
	if _, err := Load(); err == nil || !strings.Contains(err.Error(), "RUNWISP_DATABASE_URL") {
		t.Fatalf("Load with no database URL: err=%v, want RUNWISP_DATABASE_URL error", err)
	}
}

func TestLoadAPIDefaults(t *testing.T) {
	clearRunwispEnv(t)
	t.Setenv("RUNWISP_AUTH_SECRET_KEY", "test-secret-for-defaults-0123456789abcdef")
	cfg, err := LoadAPI()
	if err != nil {
		t.Fatalf("LoadAPI: %v", err)
	}
	if cfg.SMTP.Host != "" {
		t.Errorf("SMTP.Host=%q want empty (delivery disabled by default)", cfg.SMTP.Host)
	}
	if cfg.SMTP.Port != 587 {
		t.Errorf("SMTP.Port=%d want 587", cfg.SMTP.Port)
	}
	if cfg.SMTP.From != "" {
		t.Errorf("SMTP.From=%q want empty (no made-up default sender)", cfg.SMTP.From)
	}
	if cfg.SMTP.Enabled() {
		t.Errorf("SMTP.Enabled()=true want false (no host configured)")
	}
	if cfg.Access.RequireEmailVerification != "auto" {
		t.Errorf("Access.RequireEmailVerification=%q", cfg.Access.RequireEmailVerification)
	}
	if cfg.Access.SignupMode != "auto" {
		t.Errorf("Access.SignupMode=%q", cfg.Access.SignupMode)
	}
	if cfg.Auth.CookieName != "runwisp_session" {
		t.Errorf("Auth.CookieName=%q", cfg.Auth.CookieName)
	}
	if cfg.Auth.MagicLinkTTL != 15*time.Minute {
		t.Errorf("Auth.MagicLinkTTL=%v want 15m", cfg.Auth.MagicLinkTTL)
	}
}

func TestLoadDefaults(t *testing.T) {
	clearRunwispEnv(t)
	t.Setenv("RUNWISP_AUTH_SECRET_KEY", "test-secret-for-defaults-0123456789abcdef")
	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Log.Format != "text" || cfg.Log.Level != "info" || cfg.Log.Service != "station" {
		t.Errorf("Log=%+v want text/info/station", cfg.Log)
	}
	if cfg.API.HTTP.Addr != ":8787" {
		t.Errorf("HTTP.Addr=%q want :8787", cfg.API.HTTP.Addr)
	}
	// Loopback by default: /metrics must never face the public port.
	if cfg.Ops.Addr != "127.0.0.1:9787" {
		t.Errorf("Ops.Addr=%q want 127.0.0.1:9787", cfg.Ops.Addr)
	}
	if cfg.API.Database.URL != testDatabaseURL {
		t.Errorf("Database.URL=%q want %q", cfg.API.Database.URL, testDatabaseURL)
	}
	if cfg.API.Database.MaxConns != 32 {
		t.Errorf("Database.MaxConns=%d want 32", cfg.API.Database.MaxConns)
	}
}

func TestLoadAPIOverrides(t *testing.T) {
	clearRunwispEnv(t)
	t.Setenv("RUNWISP_AUTH_SECRET_KEY", "test-secret-for-overrides-0123456789abcdef")
	t.Setenv("RUNWISP_LOG_LEVEL", "debug")
	t.Setenv("RUNWISP_LOG_FORMAT", "json")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Log.Level != "debug" {
		t.Errorf("Log.Level=%q", cfg.Log.Level)
	}
	if cfg.Log.Format != "json" {
		t.Errorf("Log.Format=%q", cfg.Log.Format)
	}
}

