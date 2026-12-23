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
	// ErrOIDCOperatorLink: the email is the installation operator's, whose
	// account is linked only from their own signed-in session.
	ErrOIDCOperatorLink = errors.New("authsvc: the operator links single sign-on while signed in")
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
	// identity: sessions and the API tokens it created end, the password and
	// two-factor sign-in go, the address is stamped verified and the identity
	// linked, in one transaction. false: the row no longer holds email unverified and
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
// signs in there to add a key. So it is while the operator's account isn't
// linked to the provider: they sign in there to link it.
func (s *Service) OIDCInfo(ctx context.Context) OIDCInfo {
	if s.oidc == nil {
		return OIDCInfo{PasswordLogin: true}
	}
	return OIDCInfo{Enabled: true, Name: s.oidc.Provider.Name(), PasswordLogin: s.passwordLoginOpen(ctx), NeedsLicense: s.ssoPaused()}
}

// passwordLoginOpen reports whether anyone may still sign in with a password:
// without RUNWISP_OIDC_ONLY, else only the operator (operatorWhilePaused).
func (s *Service) passwordLoginOpen(ctx context.Context) bool {
	if !s.passwordLoginDisabled() {
		return true
	}
	op, err := s.repo.InstallationOperator(ctx)
	return err == nil && op != "" && s.operatorWhilePaused(ctx, op)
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
// and may use a password even with RUNWISP_OIDC_ONLY or an account linked to
// a provider: while the provider is paused, so a lapsed key never locks them
// out of the Station page where a new one goes in, and while their account
// isn't linked to this provider, as linking it takes a signed-in session
// (oidcUser). Everyone else stays bound by those rules: lifting them for all
// would let people the provider has disabled back in with an old password.
func (s *Service) operatorWhilePaused(ctx context.Context, userID string) bool {
	if s.oidc == nil {
		return false
	}
	op, err := s.repo.InstallationOperator(ctx)
	if err != nil || op == "" || op != userID {
		return false
	}
	if s.ssoPaused() {
		return true
	}
	u, err := s.repo.GetUserByID(ctx, userID)
	return err == nil && !s.SSOLinked(u)
}

// SSOLinked reports whether u is linked to the configured provider.
func (s *Service) SSOLinked(u domain.User) bool {
	return s.oidc != nil && u.OIDCSubject != "" && u.OIDCIssuer == s.oidc.Provider.Issuer()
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
// ride along to FinishOIDC inside the returned flow cookie, and so does
// linkUserID, the user signed in when it starts ("" for none).
func (s *Service) StartOIDC(ctx context.Context, origin, next, inviteToken, setupToken, linkUserID string) (authURL, flowCookie string, err error) {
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
		Link:        linkUserID,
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

	activeOrgID, perms, err := s.permissionsForSignIn(ctx, user)
	if err != nil {
		return OIDCLoginResult{}, err
	}
	s.learnDashURL(ctx, user.ID)
	sid, err := s.sessions.Create(ctx, user, activeOrgID, ip, ua, perms)
	if err != nil {
		return OIDCLoginResult{}, fmt.Errorf("authsvc: oidc: session: %w", err)
	}
	var refresh *string
	revalidateAt := res.Expiry
	if res.RefreshToken != "" {
		refresh = &res.RefreshToken
		revalidateAt = now.Add(oidcRevalidateEvery)
	}
	if err := s.oidc.Sessions.SetOIDC(ctx, sid, refresh, revalidateAt); err != nil {
		// A session the provider can't end must not outlive this error.
		_ = s.sessions.Revoke(ctx, sid)
		return OIDCLoginResult{}, fmt.Errorf("authsvc: oidc: session: %w", err)
	}
	return OIDCLoginResult{User: user, SessionID: sid, Next: res.Flow.Next}, nil
}

// oidcUser resolves the account for a verified identity.
func (s *Service) oidcUser(ctx context.Context, res oidc.Result) (domain.User, error) {
	id := res.Identity
	if u, err := s.oidc.Users.GetUserByOIDC(ctx, id.Issuer, id.Subject); err == nil && u.ID != "" {
		return u, nil
	}
	now := s.clock.Now().UTC()
	if u, err := s.repo.GetUserByEmail(ctx, id.Email); err == nil && u.ID != "" {
		// Linked to someone else at this provider: the address moved between
		// two identities there, and neither may take the other's account.
		// A link to another issuer is replaced (the provider was switched).
		if u.OIDCIssuer == id.Issuer && u.OIDCSubject != "" {
			return domain.User{}, ErrOIDCAccountConflict
		}
		// The operator's account holds the whole station: a provider that
		// lets anyone claim a verified address (self-registration, an admin
		// setting the flag) must not hand it over. Only the operator,
		// signed in already, links it.
		if op, err := s.repo.InstallationOperator(ctx); err != nil || (op == u.ID && res.Flow.Link != u.ID) {
			return domain.User{}, ErrOIDCOperatorLink
		}
		// Linked from the account's own session, nobody else holds it: no
		// takeover even with the address unproven.
		if u.EmailVerifiedAt == nil && res.Flow.Link != u.ID {
			return s.oidcTakeOver(ctx, u, id, now)
		}
		// A linked account signs in through the provider only: its password
		// sessions end too, or disabling it at the provider would leave them.
		if err := s.sessions.RevokeAllForUser(ctx, u.ID); err != nil {
			return domain.User{}, fmt.Errorf("authsvc: oidc: link: %w", err)
		}
		if err := s.oidc.Users.LinkUserOIDC(ctx, u.ID, id.Issuer, id.Subject, now); err != nil {
			return domain.User{}, fmt.Errorf("authsvc: oidc: link: %w", err)
		}
		u.OIDCIssuer, u.OIDCSubject = id.Issuer, id.Subject
		return u, nil
	}

	invited := res.Flow.Invite != "" && s.validateInviteFor(ctx, id.Email, res.Flow.Invite) == nil
	first := false
	gate := func(users int64) error {
		first = users == 0
		return s.checkSignupMode(users, invited, res.Flow.Setup)
	}
	name := id.Name
	if name == "" {
		name, _, _ = strings.Cut(id.Email, "@")
	}
	created, err := s.repo.InsertUserGated(ctx, domain.User{
		ID:              util.NewULID(),
		Name:            name,
		Email:           id.Email,
		EmailVerifiedAt: &now,
		CreatedAt:       now,
		UpdatedAt:       now,
		OIDCIssuer:      id.Issuer,
		OIDCSubject:     id.Subject,
	}, gate)
	switch {
	case errors.Is(err, ErrSetupRequired), errors.Is(err, ErrSignupDisabled), errors.Is(err, ErrSignupInviteOnly):
		return domain.User{}, err
	case err != nil:
		return domain.User{}, fmt.Errorf("authsvc: oidc: insert user: %w", err)
	}
	if first {
		// The instance's first account is the one that goes on to own it.
		s.dash.Learn(ctx)
	}
	return created, nil
}

// oidcTakeOver gives the address's owner the account u, which holds it
// unproven: anyone can sign up with someone else's address, and while that
// account exists the owner could not sign in. The provider proved the
// address, so, as a password reset would, the owner takes the account over:
// whoever made it loses its sessions, the API tokens it created, its
// password and its two-factor sign-in. Memberships stay with the account, as after a reset.
func (s *Service) oidcTakeOver(ctx context.Context, u domain.User, id oidc.Identity, now time.Time) (domain.User, error) {
	taken, err := s.oidc.Users.TakeOverUserOIDC(ctx, u.ID, id.Email, id.Issuer, id.Subject, now)
	if err != nil {
		return domain.User{}, fmt.Errorf("authsvc: oidc: take over: %w", err)
	}
	if !taken {
		// The row changed while the sign-in was in flight; a retry sees it.
		return domain.User{}, ErrOIDCAccountConflict
	}
	s.oidc.Logger.Warn("single sign-on took over an account whose email was never verified; its sessions, API tokens and password were revoked", "userId", u.ID)
	u.PasswordHash, u.EmailVerifiedAt = nil, &now
	u.OIDCIssuer, u.OIDCSubject = id.Issuer, id.Subject
	return u, nil
}

// SafeNext returns next if it is a path on this origin, else "/". It refuses
// anything a browser could resolve to another host: absolute URLs,
// protocol-relative "//host", backslashes (read as slashes), control
// characters.
func SafeNext(next string) string {
	if !strings.HasPrefix(next, "/") || strings.HasPrefix(next, "//") || strings.ContainsRune(next, '\\') {
		return "/"
	}
	for _, r := range next {
		if r < 0x20 || r == 0x7f {
			return "/"
		}
	}
	u, err := url.Parse(next)
	if err != nil || u.Scheme != "" || u.Host != "" || u.User != nil {
		return "/"
	}
	return next
}

// oidcVouched records the provider's latest word on the user (at nil: it
// refused to renew a session), which their API tokens follow. Best-effort: a
// failed write leaves the previous time, so tokens pause a little early or
// late, never wrongly for good.
func (s *Service) oidcVouched(ctx context.Context, userID string, at *time.Time) {
	if err := s.oidc.Users.SetUserOIDCCheckedAt(ctx, userID, at); err != nil {
		s.oidc.Logger.Warn("single sign-on: record provider check", "userId", userID, "err", err)
	}
}
