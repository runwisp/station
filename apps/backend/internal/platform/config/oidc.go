package config

import (
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"
)

// OIDCConfig is the optional single sign-on provider (OpenID Connect,
// authorization code flow with PKCE). Issuer, ClientID and ClientSecret are
// set together or not at all; with none of them, sign-in is password only.
type OIDCConfig struct {
	// Issuer is compared byte for byte with the discovery document's issuer,
	// so keep a trailing slash if the provider's issuer has one.
	Issuer       string `env:"RUNWISP_OIDC_ISSUER"`
	ClientID     string `env:"RUNWISP_OIDC_CLIENT_ID"`
	ClientSecret string `env:"RUNWISP_OIDC_CLIENT_SECRET"`
	// Name labels the sign-in button ("Sign in with <Name>").
	Name string `env:"RUNWISP_OIDC_NAME" envDefault:"SSO"`
	// AllowedDomains, when set, limits sign-in to these email domains.
	AllowedDomains []string `env:"RUNWISP_OIDC_ALLOWED_DOMAINS" envSeparator:","`
	// Scopes is space-separated and must include openid.
	Scopes string `env:"RUNWISP_OIDC_SCOPES" envDefault:"openid email profile"`
	// Only hides and refuses password sign-in and signup. The
	// `station reset-password` command keeps working.
	Only bool `env:"RUNWISP_OIDC_ONLY"`
	// APITokenDays is how long the API tokens of a user linked to the
	// provider keep working after it last vouched for them (a sign-in, or a
	// session it renewed). A refusal pauses them at once; signing in again
	// resumes them. 0 turns the check off.
	APITokenDays int `env:"RUNWISP_OIDC_API_TOKEN_DAYS" envDefault:"30"`
}

// Enabled reports whether a provider is configured.
func (c OIDCConfig) Enabled() bool { return c.Issuer != "" }

// ScopeList is Scopes split on whitespace.
func (c OIDCConfig) ScopeList() []string { return strings.Fields(c.Scopes) }

// normalize trims the values and lowercases the domains (dropping a leading
// "@"), so validate and the sign-in check see one canonical form.
func (c *OIDCConfig) normalize() {
	c.Issuer = strings.TrimSpace(c.Issuer)
	c.ClientID = strings.TrimSpace(c.ClientID)
	c.Name = strings.TrimSpace(c.Name)
	if c.Name == "" {
		c.Name = "SSO"
	}
	domains := make([]string, 0, len(c.AllowedDomains))
	for _, d := range c.AllowedDomains {
		d = strings.ToLower(strings.TrimPrefix(strings.TrimSpace(d), "@"))
		if d != "" {
			domains = append(domains, d)
		}
	}
	c.AllowedDomains = domains
}

func (c OIDCConfig) validate() error {
	if c.APITokenDays < 0 {
		return fmt.Errorf("config: RUNWISP_OIDC_API_TOKEN_DAYS must be 0 or more, got %d", c.APITokenDays)
	}
	set := 0
	for _, v := range []string{c.Issuer, c.ClientID, c.ClientSecret} {
		if v != "" {
			set++
		}
	}
	if set != 0 && set != 3 {
		return errors.New("config: RUNWISP_OIDC_ISSUER, RUNWISP_OIDC_CLIENT_ID and RUNWISP_OIDC_CLIENT_SECRET must be set together")
	}
	if set == 0 {
		if c.Only {
			return errors.New("config: RUNWISP_OIDC_ONLY=true needs RUNWISP_OIDC_ISSUER, RUNWISP_OIDC_CLIENT_ID and RUNWISP_OIDC_CLIENT_SECRET")
		}
		return nil
	}
	u, err := url.Parse(c.Issuer)
	secure := u != nil && (u.Scheme == "https" || (u.Scheme == "http" && IsLoopbackURL(c.Issuer)))
	if err != nil || u.Host == "" || !secure {
		// The ID token signing keys are fetched from the issuer: over plain
		// HTTP anyone on the path could swap them.
		return fmt.Errorf("config: RUNWISP_OIDC_ISSUER must be an https:// URL (http:// only on loopback), got %q", c.Issuer)
	}
	if !slices.Contains(c.ScopeList(), "openid") {
		return fmt.Errorf("config: RUNWISP_OIDC_SCOPES must include openid, got %q", c.Scopes)
	}
	return nil
}
