package config

import (
	"strings"
	"testing"
)

// The upload base is never derived from the dashboard URL: unset, signed PUT
// URLs stay path-only and the hub completes them per daemon connection.
func TestStoragePublicBaseDefault(t *testing.T) {
	tests := []struct{ name, dash, explicit, want string }{
		{"unset stays path-only", "", "", ""},
		{"dash URL is not a default", "https://station.example.com", "", ""},
		{"explicit wins, trailing slash trimmed", "", "https://blobs.example.com/", "https://blobs.example.com"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			clearRunwispEnv(t)
			t.Setenv("RUNWISP_AUTH_SECRET_KEY", "test-secret-0123456789abcdef0123456789")
			t.Setenv("RUNWISP_DASH_URL", tc.dash)
			t.Setenv("RUNWISP_STORAGE_BASE_URL", tc.explicit)
			cfg, err := LoadAPI()
			if err != nil {
				t.Fatalf("LoadAPI: %v", err)
			}
			if got := cfg.Storage.PublicBase; got != tc.want {
				t.Errorf("StoragePublicBase=%q want %q", got, tc.want)
			}
		})
	}
}

func TestLoadAPIValidatesDashURL(t *testing.T) {
	clearRunwispEnv(t)
	t.Setenv("RUNWISP_AUTH_SECRET_KEY", "test-secret-0123456789abcdef0123456789")
	for _, bad := range []string{"station.example.com", "ftp://station.example.com", "https://"} {
		t.Setenv("RUNWISP_DASH_URL", bad)
		if _, err := LoadAPI(); err == nil || !strings.Contains(err.Error(), "RUNWISP_DASH_URL") {
			t.Errorf("DASH_URL=%q: err=%v, want RUNWISP_DASH_URL error", bad, err)
		}
	}
	t.Setenv("RUNWISP_DASH_URL", "https://station.example.com/")
	cfg, err := LoadAPI()
	if err != nil || cfg.DashURL != "https://station.example.com" {
		t.Fatalf("LoadAPI: dash=%q err=%v", cfg.DashURL, err)
	}
}

func TestLoadAPIRejectsUnknownSMTPTLS(t *testing.T) {
	clearRunwispEnv(t)
	t.Setenv("RUNWISP_AUTH_SECRET_KEY", "test-secret-0123456789abcdef0123456789")
	t.Setenv("RUNWISP_SMTP_HOST", "smtp.example.com")
	t.Setenv("RUNWISP_DASH_URL", "https://station.example.com")
	t.Setenv("RUNWISP_SMTP_FROM", "station@example.com")
	t.Setenv("RUNWISP_SMTP_TLS", "ssl")
	if _, err := LoadAPI(); err == nil || !strings.Contains(err.Error(), "RUNWISP_SMTP_TLS") {
		t.Fatalf("LoadAPI err=%v, want RUNWISP_SMTP_TLS error", err)
	}
	for _, mode := range []string{"starttls", "implicit", "none", ""} {
		t.Setenv("RUNWISP_SMTP_TLS", mode)
		if _, err := LoadAPI(); err != nil {
			t.Fatalf("LoadAPI with SMTP_TLS=%q: %v", mode, err)
		}
	}
}

func TestIsLoopbackURL(t *testing.T) {
	for u, want := range map[string]bool{
		"http://127.0.0.1:8787": true, "http://localhost:1": true, "http://[::1]:1": true,
		"https://station.example.com": false, "http://10.0.0.5:8787": false, "": false,
	} {
		if got := IsLoopbackURL(u); got != want {
			t.Errorf("IsLoopbackURL(%q)=%v want %v", u, got, want)
		}
	}
}

// A relay needs a sender address: the operator has to name it, there is no
// made-up default.
func TestLoadAPISMTPRequiresFrom(t *testing.T) {
	clearRunwispEnv(t)
	t.Setenv("RUNWISP_AUTH_SECRET_KEY", "test-secret-0123456789abcdef0123456789")
	t.Setenv("RUNWISP_DASH_URL", "https://station.example.com")
	t.Setenv("RUNWISP_SMTP_HOST", "smtp.example.com")
	if _, err := LoadAPI(); err == nil || !strings.Contains(err.Error(), "RUNWISP_SMTP_FROM") {
		t.Fatalf("LoadAPI err=%v, want RUNWISP_SMTP_FROM error", err)
	}
	t.Setenv("RUNWISP_SMTP_FROM", "station@example.com")
	if _, err := LoadAPI(); err != nil {
		t.Fatalf("LoadAPI with from: %v", err)
	}
}
