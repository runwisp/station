package authsvc

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"strings"
	"time"

	"github.com/runwisp/station-backend/internal/auth/oidc"
	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/util"
)

// Single sign-on errors; the oidc package's errors (oidc.ErrEmailUnverified,
// oidc.ErrDomainNotAllowed, ...) pass through FinishOIDC wrapped.
var (
	ErrOIDCDisabled          = errors.New("authsvc: single sign-on is not configured")
	ErrPasswordLoginDisabled = errors.New("authsvc: password sign-in is disabled")
	// ErrOIDCAccountConflict: the email's account is already linked to
	// another identity at the same provider.
	ErrOIDCAccountConflict = errors.New("authsvc: account linked to another identity")
	// ErrOIDCNeedsLicense: the provider is an enterprise identity provider
	// and no license key is in force, so signing in through it is paused.
	ErrOIDCNeedsLicense = errors.New("authsvc: single sign-on with this provider needs a license key")
)

const (
	// oidcRevalidateEvery is how often a session with a refresh token is
	// checked with the provider.
	oidcRevalidateEvery = time.Hour
	// oidcRetryAfter is the wait after a check that failed for a reason other
	// than the provider refusing the session (network, provider down).
	oidcRetryAfter   = 5 * time.Minute
	oidcCheckTimeout = 15 * time.Second
	oidcWriteTimeout = 5 * time.Second
)

// OIDCUsers is the user-table side of single sign-on.
type OIDCUsers interface {
	GetUserByOIDC(ctx context.Context, issuer, subject string) (domain.User, error)
	// LinkUserOIDC records issuer and subject on the user and stamps an
	// unverified email verified at now.
	LinkUserOIDC(ctx context.Context, userID, issuer, subject string, now time.Time) error
	// TakeOverUserOIDC hands the unverified account holding email to the
	// identity: sessions and the API tokens it created end, the password
	// goes, the address is stamped verified and the identity linked, in one
	// transaction. false: the row no longer holds email unverified and
	// unlinked at issuer, and nothing changed.
	TakeOverUserOIDC(ctx context.Context, userID, email, issuer, subject string, now time.Time) (bool, error)
	// SetUserOIDCCheckedAt records when the provider last vouched for the
	// user (nil: it refused to); the user's API tokens follow it.
	SetUserOIDCCheckedAt(ctx context.Context, userID string, at *time.Time) error
}

// OIDCSessions is the session-table side of single sign-on (satisfied by
// *session.DBStore).
type OIDCSessions interface {
	SetOIDC(ctx context.Context, sessionID string, refreshToken *string, revalidateAt time.Time) error
	OIDC(ctx context.Context, sessionID string) (refreshToken *string, revalidateAt time.Time, ok bool, err error)
}

// OIDCDeps turns single sign-on on (see EnableOIDC).
type OIDCDeps struct {
	Provider *oidc.Provider
	Users    OIDCUsers
	Sessions OIDCSessions
	Logger   *slog.Logger
	// Enterprise marks an enterprise identity provider (oidc.EnterpriseIssuer):
	// signing in through it needs a license key in force (License).
	Enterprise bool
	License    core.License
}

// EnableOIDC turns single sign-on on. Call it once, before the listener
// serves.
func (s *Service) EnableOIDC(d OIDCDeps) {
	if d.Logger == nil {
		d.Logger = slog.New(slog.DiscardHandler)
	}
	s.oidc = &d
}

// OIDCInfo is what the sign-in pages show about single sign-on.
type OIDCInfo struct {
	Enabled       bool
	Name          string
	PasswordLogin bool
	// NeedsLicense: sign-in through the provider is paused, see ssoPaused.
	NeedsLicense bool
}

// OIDCInfo reports whether single sign-on is on, its button label, and
// whether password sign-in is still offered. While the provider is paused
// the password form is offered even with RUNWISP_OIDC_ONLY: the operator
// signs in there to add a key.
func (s *Service) OIDCInfo() OIDCInfo {
	if s.oidc == nil {
		return OIDCInfo{PasswordLogin: true}
	}
	p, paused := s.oidc.Provider, s.ssoPaused()
	return OIDCInfo{Enabled: true, Name: p.Name(), PasswordLogin: !p.Only() || paused, NeedsLicense: paused}
}

// ssoPaused reports whether signing in through the provider is paused: it is
// an enterprise identity provider and no license key is in force. Accounts,
// links and running sessions stay; new sign-ins through it are refused until
// a key is back. Checked on every call, as a key can lapse or arrive at any
// time.
func (s *Service) ssoPaused() bool {
	return s.oidc != nil && s.oidc.Enterprise && (s.oidc.License == nil || !s.oidc.License.Status().Has(core.GrantEnterpriseSSO))
}

// operatorWhilePaused reports whether userID is the installation operator
// while the provider is paused. The operator may then use a password even
// with RUNWISP_OIDC_ONLY or an account linked to the provider, so a lapsed
// key never locks them out of the Station page where a new one goes in.
// Everyone else stays bound by those rules: lifting them for all would let
// people the provider has disabled back in with an old password.
func (s *Service) operatorWhilePaused(ctx context.Context, userID string) bool {
	if !s.ssoPaused() {
		return false
	}
	op, err := s.repo.InstallationOperator(ctx)
	return err == nil && op != "" && op == userID
}

func (s *Service) passwordLoginDisabled() bool {
	return s.oidc != nil && s.oidc.Provider.Only()
}

// ssoOnly reports whether u signs in through single sign-on only: an account
// linked to the provider, while one is configured. Disabling the person at
// the provider is what ends their access, and a password would outlive it.
// Unsetting the provider config lets them use a password again, the way out
// when the provider itself is broken.
func (s *Service) ssoOnly(u domain.User) bool {
	return s.oidc != nil && u.OIDCSubject != ""
}

// StartOIDC begins a sign-in. origin is the request's public origin, used for
// the callback URL unless the dashboard URL is configured. next (a
// same-origin path, anything else becomes "/"), inviteToken and setupToken
// ride along to FinishOIDC inside the returned flow cookie.
func (s *Service) StartOIDC(ctx context.Context, origin, next, inviteToken, setupToken string) (authURL, flowCookie string, err error) {
	if s.oidc == nil {
		return "", "", ErrOIDCDisabled
	}
	if s.ssoPaused() {
		s.oidc.Logger.Warn(OIDCPausedLog)
		return "", "", ErrOIDCNeedsLicense
	}
	// Only a pinned URL: a learned one may name another host than the one this
	// browser is on, which wouldn't get the flow cookie back.
	base := s.dash.Pinned()
	if base == "" {
		base = origin
	}
	authURL, flowCookie, err = s.oidc.Provider.Begin(ctx, oidc.Flow{
		RedirectURI: base + OIDCCallbackPath,
		Next:        SafeNext(next),
		Invite:      inviteToken,
		Setup:       setupToken,
	})
	if err != nil {
		s.oidc.Logger.Warn("single sign-on could not start", "err", err)
	}
	return authURL, flowCookie, err
}

// OIDCPausedLog is what the station logs when it refuses an enterprise
// provider's sign-in for want of a license key.
const OIDCPausedLog = "single sign-on paused: this identity provider needs a license key (https://runwisp.com/licensing); the installation operator can still sign in with a password and add one on the Station page"

// OIDCCallbackPath is where the provider sends the browser back.
const OIDCCallbackPath = "/api/v1/auth/oidc/callback"

// OIDCLoginResult is a finished single sign-on.
type OIDCLoginResult struct {
	User      domain.User
	SessionID string
	// Next is the same-origin path to land on.
	Next string
}

// FinishOIDC completes a sign-in from the provider's callback: it verifies
// the attempt, finds the account (by provider identity, else by email, which
// links it), or creates one where the signup rules allow, and starts a
// session that is re-checked with the provider (see RevalidateSession).
// Failures are logged (never with a token or code): the browser only learns
// a coarse reason.
func (s *Service) FinishOIDC(ctx context.Context, flowCookie, state, code, ip, ua string) (OIDCLoginResult, error) {
	if s.oidc == nil {
		return OIDCLoginResult{}, ErrOIDCDisabled
	}
	out, err := s.finishOIDC(ctx, flowCookie, state, code, ip, ua)
	if err != nil {
		s.oidc.Logger.Info("single sign-on refused", "ip", ip, "err", err)
	}
	return out, err
}

func (s *Service) finishOIDC(ctx context.Context, flowCookie, state, code, ip, ua string) (OIDCLoginResult, error) {
	// Again here: the key may have lapsed since the sign-in started.
	if s.ssoPaused() {
		return OIDCLoginResult{}, ErrOIDCNeedsLicense
	}
	res, err := s.oidc.Provider.Finish(ctx, flowCookie, state, code)
	if err != nil {
		return OIDCLoginResult{}, err
	}
	user, err := s.oidcUser(ctx, res)
	if err != nil {
		return OIDCLoginResult{}, err
	}
	now := s.clock.Now().UTC()
	s.oidcVouched(ctx, user.ID, &now)

