package authsvc

import (
	"context"
	"errors"
	"fmt"

	"github.com/runwisp/station-backend/internal/auth/password"
	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/platform/pagecursor"
	"github.com/runwisp/station-backend/internal/rbac"
	"github.com/runwisp/station-backend/internal/util"
)

// LoginResult is returned by Service.Login.
type LoginResult struct {
	User      domain.User
	SessionID string
}

// MeResult is returned by Service.Me and Service.SetActiveOrg.
type MeResult struct {
	User domain.User
	// ActiveOrg is the session's active org while the user is still an
	// active member of it and it isn't deleted; nil otherwise.
	ActiveOrg   *domain.Organization
	Permissions []string
	// Operator: the user is the installation operator (the account that
	// claimed the setup), signed in with a session rather than an API token.
	Operator bool
}

// Login verifies credentials, resolves permissions for the first active
// membership (if any), and creates a session. With single sign-on only
// (RUNWISP_OIDC_ONLY) it returns ErrPasswordLoginDisabled, except for the
// installation operator while an enterprise provider is paused for want of a
// license key (others get ErrOIDCNeedsLicense then).
func (s *Service) Login(ctx context.Context, email, pw, ip, ua string) (LoginResult, error) {
	if s.passwordLoginDisabled() && !s.ssoPaused() {
		return LoginResult{}, ErrPasswordLoginDisabled
	}
	email = util.NormalizeEmail(email)
	// Counted by address, before the lookup, so unknown addresses throttle
	// like known ones and a 429 doesn't say which have accounts.
	if err := password.Throttle(ctx, s.attempts, email); err != nil {
		return LoginResult{}, err
	}

	user, err := s.repo.GetUserByEmail(ctx, email)
	if err != nil || user.ID == "" || user.PasswordHash == nil {
		// Spend one bcrypt compare so an unknown email costs the same as a
		// wrong password: no user-enumeration timing oracle.
		password.Dummy()
		return LoginResult{}, ErrInvalidCredentials
	}
	if err := password.Check(*user.PasswordHash, pw); err != nil {
		return LoginResult{}, ErrInvalidCredentials
	}
	if (s.passwordLoginDisabled() || s.ssoOnly(user)) && !s.operatorWhilePaused(ctx, user.ID) {
		if s.ssoPaused() {
			return LoginResult{}, ErrOIDCNeedsLicense
		}
		return LoginResult{}, ErrPasswordLoginDisabled
	}
	// Checked after the password so the verified state doesn't leak.
	if s.access.RequireEmailVerification && user.EmailVerifiedAt == nil {
		return LoginResult{}, ErrEmailNotVerified
	}

	activeOrgID, perms, err := s.permissionsForSignIn(ctx, user)
	if err != nil {
		return LoginResult{}, err
	}
	s.learnDashURL(ctx, user.ID)

	sid, err := s.sessions.Create(ctx, user, activeOrgID, ip, ua, perms)
	if err != nil {
		return LoginResult{}, fmt.Errorf("authsvc: login: session: %w", err)
	}

	return LoginResult{User: user, SessionID: sid}, nil
}

// Logout revokes a single session.
func (s *Service) Logout(ctx context.Context, sessionID string) error {
	return s.sessions.Revoke(ctx, sessionID)
}

// Me returns the user, the active org, and the cached permission slice from
// the session blob. The user's other orgs page through ListMyOrgs.
func (s *Service) Me(ctx context.Context, sess core.Session) (MeResult, error) {
	user, err := s.repo.GetUserByID(ctx, sess.UserID)
	if err != nil {
		return MeResult{}, fmt.Errorf("authsvc: me: user: %w", err)
	}
	var active *domain.Organization
	if sess.ActiveOrgID != "" {
		_, org, member, err := s.memberIn(ctx, sess.UserID, sess.ActiveOrgID)
		switch {
		case errors.Is(err, core.ErrOrgDeleted):
		case err != nil:
			return MeResult{}, fmt.Errorf("authsvc: me: %w", err)
		case member:
			active = &org
		}
	}

	perms := sess.Permissions
	if perms == nil {
		perms = []string{}
	}

	return MeResult{
		User:        user,
		ActiveOrg:   active,
		Permissions: perms,
		Operator:    s.isOperator(ctx, sess),
	}, nil
}

