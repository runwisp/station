// Package oidc signs users in with one OpenID Connect provider: the
// authorization code flow with PKCE, state and nonce, ID token verification,
// and refresh-token checks of a running session.
//
// Provider tokens never leave this package in the clear: the refresh token is
// returned and taken back sealed (AES-GCM, key derived from the auth secret),
// and nothing here logs a token, code or verifier.
package oidc

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	gooidc "github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"

	"github.com/runwisp/station-backend/internal/platform/config"
	"github.com/runwisp/station-backend/internal/platform/secretbox"
	"github.com/runwisp/station-backend/internal/platform/timex"
	"github.com/runwisp/station-backend/internal/util"
)

// Errors returned by Finish and Refresh.
var (
	// ErrUnavailable: the provider's discovery document can't be fetched.
	ErrUnavailable = errors.New("oidc: provider unavailable")
	// ErrInvalidFlow: the flow cookie is missing, forged or expired, or the
	// state the provider sent back is not the one it was started with.
	ErrInvalidFlow = errors.New("oidc: invalid sign-in attempt")
	// ErrInvalidToken: the code exchange failed or the ID token was refused
	// (signature, issuer, audience, expiry, nonce).
	ErrInvalidToken = errors.New("oidc: ID token refused")
	// ErrEmailUnverified: the provider doesn't vouch for the email address.
	ErrEmailUnverified = errors.New("oidc: email not verified by the provider")
	// ErrDomainNotAllowed: the email is outside RUNWISP_OIDC_ALLOWED_DOMAINS.
	ErrDomainNotAllowed = errors.New("oidc: email domain not allowed")
	// ErrRevoked: the provider refused the refresh token (the user was
	// disabled or removed, or the grant was revoked), or it can no longer be
	// decrypted.
	ErrRevoked = errors.New("oidc: refresh refused")
)

const (
	httpTimeout   = 10 * time.Second
	bootDiscovery = 5 * time.Second
	// HKDF labels keeping the flow-cookie and refresh-token keys apart from
	// each other and from every other use of the auth secret.
	flowKeyLabel  = "runwisp-oidc-flow-v1"
	tokenKeyLabel = "runwisp-oidc-token-v1"
)

// Identity is the verified account at the provider.
type Identity struct {
	Issuer  string
	Subject string
	// Email is lowercased; the provider marked it verified.
	Email string
	// Name is the display name claim, else preferred_username, else "".
	Name string
}

// Result is a finished sign-in.
type Result struct {
	Identity Identity
	Flow     Flow
	// RefreshToken is sealed; "" when the provider issued none.
	RefreshToken string
	// Expiry is the ID token's expiry.
	Expiry time.Time
}

// Provider is the configured OpenID Connect provider. Discovery happens at
// New and, if that failed, again on each use until it succeeds.
type Provider struct {
	cfg      config.OIDCConfig
	flowBox  *secretbox.Box
	tokenBox *secretbox.Box
	client   *http.Client
	clock    timex.Clock

	mu   sync.Mutex
	disc *discovered // nil until discovery succeeds
}

type discovered struct {
	verifier *gooidc.IDTokenVerifier
	endpoint oauth2.Endpoint
}

// New builds the provider for cfg (which must be Enabled) and tries discovery
// once; a failure is logged and retried on first use, so a provider that is
// down doesn't keep the station from starting.
func New(ctx context.Context, cfg config.OIDCConfig, authSecret string, clock timex.Clock, logger *slog.Logger) (*Provider, error) {
	flowBox, err := deriveBox(authSecret, flowKeyLabel)
	if err != nil {
		return nil, err
	}
	tokenBox, err := deriveBox(authSecret, tokenKeyLabel)
	if err != nil {
		return nil, err
	}
	p := &Provider{
		cfg:      cfg,
		flowBox:  flowBox,
		tokenBox: tokenBox,
		client:   &http.Client{Timeout: httpTimeout},
		clock:    clock,
	}
	bootCtx, cancel := context.WithTimeout(ctx, bootDiscovery)
	defer cancel()
	if _, err := p.discover(bootCtx); err != nil {
		logger.Warn("single sign-on provider unreachable; retrying on first sign-in", "issuer", cfg.Issuer, "err", err)
	}
	return p, nil
}

func deriveBox(secret, label string) (*secretbox.Box, error) {
	key, err := secretbox.DeriveKey([]byte(secret), label)
	if err != nil {
		return nil, fmt.Errorf("oidc: derive key: %w", err)
	}
	return secretbox.New(key)
}

// Name is the provider's label for the sign-in button.
func (p *Provider) Name() string { return p.cfg.Name }

// Only reports whether password sign-in and signup are turned off.
func (p *Provider) Only() bool { return p.cfg.Only }

// Issuer is the configured issuer, the one every identity it verifies names.
func (p *Provider) Issuer() string { return p.cfg.Issuer }

func (p *Provider) discover(ctx context.Context) (*discovered, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.disc != nil {
		return p.disc, nil
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), httpTimeout)
	defer cancel()
	// The key set keeps using this client (not ctx) for later fetches.
	prov, err := gooidc.NewProvider(gooidc.ClientContext(ctx, p.client), p.cfg.Issuer)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrUnavailable, err)
	}
	p.disc = &discovered{
		verifier: prov.Verifier(&gooidc.Config{ClientID: p.cfg.ClientID, Now: p.clock.Now}),
		endpoint: prov.Endpoint(),
	}
	return p.disc, nil
}

func (p *Provider) oauth(d *discovered, redirectURI string) *oauth2.Config {
	return &oauth2.Config{
		ClientID:     p.cfg.ClientID,
		ClientSecret: p.cfg.ClientSecret,
		Endpoint:     d.endpoint,
		RedirectURL:  redirectURI,
		Scopes:       p.cfg.ScopeList(),
	}
}

func (p *Provider) httpCtx(ctx context.Context) context.Context {
	return context.WithValue(ctx, oauth2.HTTPClient, p.client)
}

// Begin starts a sign-in: it returns the provider URL to send the browser to
// and the sealed flow cookie that Finish needs back, binding the attempt to
// this browser (state), the ID token to this attempt (nonce) and the code to
// this station (PKCE).
func (p *Provider) Begin(ctx context.Context, f Flow) (authURL, flowCookie string, err error) {
	d, err := p.discover(ctx)
	if err != nil {
		return "", "", err
	}
	st := flowState{
		Flow:     f,
		State:    rand.Text(),
		Nonce:    rand.Text(),
		Verifier: oauth2.GenerateVerifier(),
		Exp:      p.clock.Now().Add(FlowTTL).Unix(),
	}
	cookie, err := p.sealFlow(st)
	if err != nil {
		return "", "", err
	}
	u := p.oauth(d, f.RedirectURI).AuthCodeURL(st.State, gooidc.Nonce(st.Nonce), oauth2.S256ChallengeOption(st.Verifier))
	return u, cookie, nil
}

// Finish completes a sign-in from the provider's callback (state, code) and
// the flow cookie Begin issued.
func (p *Provider) Finish(ctx context.Context, flowCookie, state, code string) (Result, error) {
	st, err := p.openFlow(flowCookie, state)
	if err != nil {
		return Result{}, err
	}
	if code == "" {
		return Result{}, fmt.Errorf("%w: no code", ErrInvalidFlow)
	}
	d, err := p.discover(ctx)
	if err != nil {
		return Result{}, err
	}
	tok, err := p.oauth(d, st.RedirectURI).Exchange(p.httpCtx(ctx), code, oauth2.VerifierOption(st.Verifier))
	if err != nil {
		return Result{}, fmt.Errorf("%w: code exchange: %s", ErrInvalidToken, describe(err))
	}
	rawID, _ := tok.Extra("id_token").(string)
	if rawID == "" {
		return Result{}, fmt.Errorf("%w: no ID token in the token response", ErrInvalidToken)
	}
	idt, err := d.verifier.Verify(ctx, rawID)
	if err != nil {
		return Result{}, fmt.Errorf("%w: %w", ErrInvalidToken, err)
	}
	if subtle.ConstantTimeCompare([]byte(idt.Nonce), []byte(st.Nonce)) != 1 {
		return Result{}, fmt.Errorf("%w: nonce mismatch", ErrInvalidToken)
	}
	id, err := p.identity(idt)
	if err != nil {
		return Result{}, err
	}
	res := Result{Identity: id, Flow: st.Flow, Expiry: idt.Expiry}
	if tok.RefreshToken != "" {
		if res.RefreshToken, err = p.tokenBox.Seal(tok.RefreshToken); err != nil {
			return Result{}, fmt.Errorf("oidc: seal refresh token: %w", err)
		}
	}
	return res, nil
}

// identity reads the account out of a verified ID token and applies the
// email rules.
func (p *Provider) identity(idt *gooidc.IDToken) (Identity, error) {
	var c struct {
		Email             string `json:"email"`
		EmailVerified     any    `json:"email_verified"`
		Name              string `json:"name"`
		PreferredUsername string `json:"preferred_username"`
		AuthorizedParty   string `json:"azp"`
	}
	if err := idt.Claims(&c); err != nil {
		return Identity{}, fmt.Errorf("%w: claims: %w", ErrInvalidToken, err)
	}
	// With several audiences the token must have been issued to this client.
	if len(idt.Audience) > 1 && c.AuthorizedParty != p.cfg.ClientID {
		return Identity{}, fmt.Errorf("%w: issued to another client", ErrInvalidToken)
	}
	email := util.NormalizeEmail(c.Email)
	at := strings.LastIndexByte(email, '@')
	if at <= 0 || at == len(email)-1 {
		return Identity{}, fmt.Errorf("%w: no email claim (is the email scope granted?)", ErrEmailUnverified)
	}
	// Some providers send the claim as a string.
	if c.EmailVerified != true && c.EmailVerified != "true" {
		return Identity{}, ErrEmailUnverified
	}
	if !p.domainAllowed(email[at+1:]) {
		return Identity{}, ErrDomainNotAllowed
	}
	name := strings.TrimSpace(c.Name)
	if name == "" {
		name = strings.TrimSpace(c.PreferredUsername)
	}
	return Identity{Issuer: idt.Issuer, Subject: idt.Subject, Email: email, Name: name}, nil
}

func (p *Provider) domainAllowed(domain string) bool {
	if len(p.cfg.AllowedDomains) == 0 {
		return true
	}
	for _, d := range p.cfg.AllowedDomains {
		if d == domain {
			return true
		}
	}
	return false
}

// Refresh redeems a sealed refresh token and returns the sealed token to keep
// (the provider may rotate it). ErrRevoked means the provider refused it for
// good; any other error (network, provider down) is worth retrying later.
func (p *Provider) Refresh(ctx context.Context, sealed string) (string, error) {
	rt, err := p.tokenBox.Open(sealed)
	if err != nil {
		return "", fmt.Errorf("%w: stored token does not decrypt", ErrRevoked)
	}
	d, err := p.discover(ctx)
	if err != nil {
		return "", err
	}
	tok, err := p.oauth(d, "").TokenSource(p.httpCtx(ctx), &oauth2.Token{RefreshToken: rt}).Token()
	if err != nil {
		var re *oauth2.RetrieveError
		// A 4xx answer is the provider's verdict on the grant; 429, 5xx
		// and transport errors are not.
		if errors.As(err, &re) && re.Response != nil && re.Response.StatusCode >= 400 &&
			re.Response.StatusCode < 500 && re.Response.StatusCode != http.StatusTooManyRequests {
			return "", fmt.Errorf("%w: %s", ErrRevoked, describe(err))
		}
		return "", fmt.Errorf("oidc: refresh: %s", describe(err))
	}
	return p.tokenBox.Seal(tok.RefreshToken)
}

// describe summarizes a token-endpoint error without its response body.
func describe(err error) string {
	var re *oauth2.RetrieveError
	if errors.As(err, &re) {
		if re.Response != nil {
			return fmt.Sprintf("token endpoint answered %d %s", re.Response.StatusCode, re.ErrorCode)
		}
		return "token endpoint error " + re.ErrorCode
	}
	return err.Error()
}
