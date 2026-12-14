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

func TestLoadSchedulerWorkerClaimMax(t *testing.T) {
	clearRunwispEnv(t)
	def, err := LoadScheduler()
	if err != nil {
		t.Fatalf("LoadScheduler: %v", err)
	}
	if def.WorkerClaimMax != 1 {
		t.Errorf("WorkerClaimMax default=%d want 1", def.WorkerClaimMax)
	}
	if def.DisconnectGrace != 30*time.Second {
		t.Errorf("DisconnectGrace default=%v want 30s", def.DisconnectGrace)
	}

	t.Setenv("RUNWISP_SCHED_WORKER_CLAIM_MAX", "8")
	over, err := LoadScheduler()
	if err != nil {
		t.Fatalf("LoadScheduler override: %v", err)
	}
	if over.WorkerClaimMax != 8 {
		t.Errorf("WorkerClaimMax override=%d want 8", over.WorkerClaimMax)
	}
}

func TestSchedulerCheckUpdates(t *testing.T) {
	clearRunwispEnv(t)
	for env, want := range map[string]bool{"": true, "false": false, "true": true} {
		t.Setenv("RUNWISP_CHECK_UPDATES", env)
		if env == "" {
			os.Unsetenv("RUNWISP_CHECK_UPDATES")
		}
		cfg, err := LoadScheduler()
		if err != nil {
			t.Fatalf("LoadScheduler(RUNWISP_CHECK_UPDATES=%q): %v", env, err)
		}
		if cfg.CheckUpdates != want {
			t.Errorf("CheckUpdates(RUNWISP_CHECK_UPDATES=%q) = %v, want %v", env, cfg.CheckUpdates, want)
		}
	}
}

func TestTrustedProxyPrefixes(t *testing.T) {
	c := HTTPConfig{TrustedProxies: []string{"10.0.0.0/8", " 192.0.2.1 ", "", "fd00::1"}}
	got, err := c.TrustedProxyPrefixes()
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	want := []string{"10.0.0.0/8", "192.0.2.1/32", "fd00::1/128"}
	if len(got) != len(want) {
		t.Fatalf("got %d prefixes, want %d (%v)", len(got), len(want), got)
	}
	for i, p := range got {
		if p.String() != want[i] {
			t.Errorf("prefix[%d]=%s want %s", i, p, want[i])
		}
	}
	if _, err := (HTTPConfig{TrustedProxies: []string{"not-a-cidr"}}).TrustedProxyPrefixes(); err == nil {
		t.Fatal("junk entry must error, not silently mistrust the ingress")
	}
}

// welcome.maxFrameBytes may not go below the protocol's 1 MiB minimum.
func TestLoadHubRefusesSmallFrames(t *testing.T) {
	clearRunwispEnv(t)
	t.Setenv("RUNWISP_HUB_MAX_FRAME_BYTES", "1048575")
	if _, err := LoadHub(); err == nil || !strings.Contains(err.Error(), "RUNWISP_HUB_MAX_FRAME_BYTES") {
		t.Fatalf("LoadHub below 1 MiB: err=%v, want RUNWISP_HUB_MAX_FRAME_BYTES error", err)
	}
	t.Setenv("RUNWISP_HUB_MAX_FRAME_BYTES", "1048576")
	if _, err := LoadHub(); err != nil {
		t.Fatalf("LoadHub at 1 MiB: %v", err)
	}
}

// The heartbeat and stats intervals may not go below the protocol's 1 s
// minimum, and the heartbeat timeout must outlast its interval.
func TestLoadHubValidatesHeartbeat(t *testing.T) {
	for _, tc := range []struct{ interval, timeout, wantErr string }{
		{"999ms", "45s", "RUNWISP_HUB_HEARTBEAT_INTERVAL"},
		{"15s", "15s", "RUNWISP_HUB_HEARTBEAT_TIMEOUT"},
		{"1s", "2s", ""},
	} {
		clearRunwispEnv(t)
		t.Setenv("RUNWISP_HUB_HEARTBEAT_INTERVAL", tc.interval)
		t.Setenv("RUNWISP_HUB_HEARTBEAT_TIMEOUT", tc.timeout)
		_, err := LoadHub()
		if tc.wantErr == "" && err != nil || tc.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tc.wantErr)) {
			t.Errorf("interval %s timeout %s: err=%v, want %q", tc.interval, tc.timeout, err, tc.wantErr)
		}
	}
	// Stats: off, or the protocol's 1 s minimum.
	for interval, ok := range map[string]bool{"0s": true, "999ms": false, "1s": true} {
		clearRunwispEnv(t)
		t.Setenv("RUNWISP_HUB_STATS_INTERVAL", interval)
		if _, err := LoadHub(); (err == nil) != ok {
			t.Errorf("stats interval %s: err=%v", interval, err)
		}
	}
}

func TestResolveSetupToken(t *testing.T) {
	secret := strings.Repeat("s", 32)
	a, err := AccessConfig{}.ResolveSetupToken(secret)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := AccessConfig{}.ResolveSetupToken(secret)
	if a != b || len(a) != 26 {
		t.Fatalf("derived tokens %q, %q: want the same 26-character token every boot", a, b)
	}
	if other, _ := (AccessConfig{}).ResolveSetupToken(strings.Repeat("t", 32)); other == a {
		t.Fatal("another secret derived the same token")
	}
	if pinned, _ := (AccessConfig{SetupToken: "pinned"}).ResolveSetupToken(secret); pinned != "pinned" {
		t.Fatalf("pinned token ignored: %q", pinned)
	}
}
