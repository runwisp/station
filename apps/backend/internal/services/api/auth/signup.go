package authsvc

import (
	"cmp"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"errors"
	"fmt"
	"log/slog"
	"strings"

	"github.com/runwisp/station-backend/internal/auth/magiclink"
	"github.com/runwisp/station-backend/internal/auth/password"
	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/platform/config"
	"github.com/runwisp/station-backend/internal/util"
)

// SignupResult is returned by Service.Signup.
type SignupResult struct {
	User                      domain.User
	SessionID                 string
	EmailVerificationRequired bool
}

// Signup creates a user and issues a session. With single sign-on only
// (RUNWISP_OIDC_ONLY) it returns ErrPasswordLoginDisabled.
//
// Behavior is shaped by the resolved AccessPolicy:
//   - The first account (empty user table) needs setupToken, the secret the
//     station logged at boot (see ArmSetup), in every mode: port 8787 may be
//     public, and whoever signs up first can administer everything.
//   - After that, SignupMode=open accepts any well-formed request,
//     SignupMode=disabled rejects every request and
//     SignupMode=invite-only accepts only signups carrying a valid invite
//     token whose identifier matches the supplied email.
//
// An email that already has an account gets ErrEmailTaken when no
// verification email would be sent; otherwise the response looks like a new
// signup's and the owner is mailed a note (see SendAccountExists).
//
// When RequireEmailVerification is false (e.g. SMTP is disabled), or the
// signup carries a valid invite, it gets a session right away, unverified.
// Otherwise a verification email is sent, no session is issued
// (Login refuses unverified users), and a delivery failure surfaces as
// ErrEmailDeliveryFailed instead of being silently swallowed, so the dash
// can render an honest error.
func (s *Service) Signup(ctx context.Context, email, pw, name, ip, ua, inviteToken, setupToken string) (SignupResult, error) {
	// While an enterprise provider is paused for want of a license key, the
	// first account may still be made with a password (the setup token is
	// checked below), or a fresh station could never be claimed.
	if s.passwordLoginDisabled() {
		if !s.ssoPaused() {
			return SignupResult{}, ErrPasswordLoginDisabled
		}
		if needsSetup, err := s.NeedsSetup(ctx); err != nil || !needsSetup {
			return SignupResult{}, ErrOIDCNeedsLicense
		}
	}
	email = util.NormalizeEmail(email)

	invited := inviteToken != "" && s.validateInviteFor(ctx, email, inviteToken) == nil
	// A cheap early refusal before the password hash; the insert below
	// re-checks under the signup lock, which is what closes the race.
	users, err := s.repo.CountUsers(ctx)
	if err != nil {
		return SignupResult{}, fmt.Errorf("authsvc: signup gate: count users: %w", err)
	}
	// first is set by the gate's locked recount inside the insert.
	first := false
	gate := func(users int64) error { first = users == 0; return s.checkSignupMode(users, invited, setupToken) }
	if err := gate(users); err != nil {
		return SignupResult{}, err
	}

	// Hashed before the taken-email check so both outcomes cost the same.
	hash, err := password.Hash(pw)
	if err != nil {
		return SignupResult{}, fmt.Errorf("authsvc: signup: hash: %w", err)
	}

	now := s.clock.Now().UTC()
	user := domain.User{
		ID:           util.NewULID(),
		Name:         name,
		Email:        email,
		PasswordHash: &hash,
		CreatedAt:    now,
		UpdatedAt:    now,
	}
	needsVerify := s.access.RequireEmailVerification && !invited

	if existing, err := s.repo.GetUserByEmail(ctx, email); err == nil && existing.ID != "" {
		if !needsVerify {
			// No email goes out, so there is nothing to hide behind: the
			// caller is told plainly (and an invitee already knows the
			// address is theirs).
			return SignupResult{}, ErrEmailTaken
		}
		// Answer exactly like a new signup awaiting verification, so the
		// endpoint can't be used to learn which addresses have accounts,
		// and mail the owner a note instead of a verification link.
		if !s.mailAllowed(ctx, email) {
			return SignupResult{User: user, EmailVerificationRequired: true}, nil
		}
		if err := s.sendAccountExists(ctx, email); err != nil {
			return SignupResult{}, err
		}
		return SignupResult{User: user, EmailVerificationRequired: true}, nil
	}
	// The address stays unproven even with an invite: the inviter can copy
	// the invite's link (orgmgmt.InviteLink) and sign up as the invitee, and
	// a verified address is trusted by other orgs' invites and by single
	// sign-on (see orgmgmt.callerEmail, oidcUser). Only a link mailed by the
	// station proves it.

	created, err := s.repo.InsertUserGated(ctx, user, gate)
	switch {
	case errors.Is(err, ErrSetupRequired), errors.Is(err, ErrSetupDone), errors.Is(err, ErrSignupDisabled), errors.Is(err, ErrSignupInviteOnly):
		return SignupResult{}, err
	case err != nil:
		return SignupResult{}, fmt.Errorf("authsvc: signup: insert: %w", err)
	}
	if first {
		// The instance's first account is the one that goes on to own it, and
		// its verification email below needs the URL already.
		s.dash.Learn(ctx)
	}

	if needsVerify {
		if err := s.sendVerification(ctx, "signup", created.ID, email); err != nil {
			return SignupResult{}, err
		}
		return SignupResult{User: created, EmailVerificationRequired: true}, nil
	}

	sid, err := s.sessions.Create(ctx, created, "", ip, ua, nil)
	if err != nil {
		return SignupResult{}, fmt.Errorf("authsvc: signup: session: %w", err)
	}
	// An invitee can join right away, but signs in again only once verified.
	if invited && s.access.RequireEmailVerification {
		if err := s.sendVerification(ctx, "signup", created.ID, email); err != nil {
			slog.Default().Warn("authsvc: signup: invitee verification", "err", err)
		}
	}

	return SignupResult{User: created, SessionID: sid}, nil
}

func (s *Service) checkSignupMode(users int64, invited bool, setupToken string) error {
	if users == 0 {
		// First-account bootstrap, in every mode: only whoever can read the
		// station's logs. The first account runs the instance, and its
		// sign-in teaches the station the URL every emailed link points to.
		if s.setupToken == "" || subtle.ConstantTimeCompare([]byte(setupToken), []byte(s.setupToken)) != 1 {
			return ErrSetupRequired
		}
		return nil
	}
	switch s.access.SignupMode {
	case config.SignupOpen, "":
		return nil
	case config.SignupDisabled, config.SignupInviteOnly:
	default:
		return fmt.Errorf("authsvc: signup gate: unknown mode %q", s.access.SignupMode)
	}
	if setupToken != "" && !invited {
		// The setup link again, after the first account exists: most likely
		// that signup's verification email failed and this is the retry.
		// The account is there; signing in is the way on.
		return ErrSetupDone
	}
	if s.access.SignupMode == config.SignupDisabled {
		return ErrSignupDisabled
	}
	if !invited {
		return ErrSignupInviteOnly
	}
	return nil
}

// ArmSetup prepares the first-account bootstrap. While no user exists, it
// sets the setup token (token, or a fresh random one when token is "") and
// returns the signup link carrying it (base + "/signup?setup=<token>") for
// the host to log; otherwise it returns "". Call it once, before the
// listener serves. The station passes a token derived from its auth secret
// (config.AccessConfig.ResolveSetupToken), so the link survives restarts.
func (s *Service) ArmSetup(ctx context.Context, base, token string) (string, error) {
	needs, err := s.NeedsSetup(ctx)
	if err != nil || !needs {
		return "", err
	}
	s.setupToken = cmp.Or(token, rand.Text())
	return base + "/signup?setup=" + s.setupToken, nil
}

// NeedsSetup reports whether the instance is unclaimed: no account exists
// yet, so the first one needs the setup link.
func (s *Service) NeedsSetup(ctx context.Context) (bool, error) {
	if s.claimed.Load() {
		return false, nil
	}
	n, err := s.repo.CountUsers(ctx)
	if err != nil {
		return false, fmt.Errorf("authsvc: count users: %w", err)
	}
	if n > 0 {
		s.claimed.Store(true)
		return false, nil
	}
	return true, nil
}

// validateInviteFor confirms the supplied invite token is currently valid
// AND addressed to email. The token is *not* consumed: the existing
// AcceptInvite flow runs after first login and remains the single point
// where the verifications row is deleted.
func (s *Service) validateInviteFor(ctx context.Context, email, fullToken string) error {
	now := s.clock.Now().UTC()
	row, err := s.repo.GetVerificationByValueHash(ctx, magiclink.TokenHash(fullToken), now)
	if err != nil {
		return ErrSignupInviteOnly
	}
	const prefix = "invite:"
	if !strings.HasPrefix(row.Identifier, prefix) {
		return ErrSignupInviteOnly
	}
	rest := row.Identifier[len(prefix):]
	colon := strings.IndexByte(rest, ':')
	if colon <= 0 || colon == len(rest)-1 {
		return ErrSignupInviteOnly
	}
	inviteEmail := rest[colon+1:]
	if util.NormalizeEmail(inviteEmail) != email {
		return ErrSignupInviteOnly
	}
	if err := s.sender.VerifyTokenForIdentifier(row.Identifier, fullToken, row.ExpiresAt, now); err != nil {
		return ErrSignupInviteOnly
	}
	return nil
}
