package config

import (
	"slices"
	"strings"
	"testing"
)

func TestLoadAPIOIDC(t *testing.T) {
	base := map[string]string{
		"RUNWISP_AUTH_SECRET_KEY":    "test-secret-0123456789abcdef0123456789",
		"RUNWISP_OIDC_ISSUER":        "https://id.example.com/realms/main",
		"RUNWISP_OIDC_CLIENT_ID":     "station",
		"RUNWISP_OIDC_CLIENT_SECRET": "s3cret",
	}
	load := func(t *testing.T, over map[string]string) (APIConfig, error) {
		t.Helper()
		clearRunwispEnv(t)
		for k, v := range base {
			t.Setenv(k, v)
		}
		for k, v := range over {
			t.Setenv(k, v)
		}
		return LoadAPI()
	}

	cfg, err := load(t, map[string]string{"RUNWISP_OIDC_ALLOWED_DOMAINS": " Example.com, @corp.test ,"})
	if err != nil {
		t.Fatalf("valid config: %v", err)
	}
	if !cfg.OIDC.Enabled() || cfg.OIDC.Name != "SSO" || !slices.Equal(cfg.OIDC.AllowedDomains, []string{"example.com", "corp.test"}) {
		t.Errorf("parsed = %+v", cfg.OIDC)
	}

	for name, over := range map[string]map[string]string{
		"partial":          {"RUNWISP_OIDC_CLIENT_SECRET": ""},
		"plain http":       {"RUNWISP_OIDC_ISSUER": "http://id.example.com"},
		"no openid scope":  {"RUNWISP_OIDC_SCOPES": "email profile"},
		"only without sso": {"RUNWISP_OIDC_ISSUER": "", "RUNWISP_OIDC_CLIENT_ID": "", "RUNWISP_OIDC_CLIENT_SECRET": "", "RUNWISP_OIDC_ONLY": "true"},
	} {
		if _, err := load(t, over); err == nil || !strings.Contains(err.Error(), "RUNWISP_OIDC_") {
			t.Errorf("%s: err = %v, want an RUNWISP_OIDC_ error", name, err)
		}
	}
	if _, err := load(t, map[string]string{"RUNWISP_OIDC_ISSUER": "http://127.0.0.1:5556/dex"}); err != nil {
		t.Errorf("loopback http issuer: %v", err)
	}
}
