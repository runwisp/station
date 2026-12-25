package authsvc

import (
	"context"
	"errors"
	"fmt"

	"github.com/runwisp/station-backend/internal/auth/password"
	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/platform/pagecursor"
	"github.com/runwisp/station-backend/internal/platform/ptr"
	"github.com/runwisp/station-backend/internal/rbac"
	"github.com/runwisp/station-backend/internal/util"
)

// LoginResult is returned by Service.Login.
type LoginResult struct {
	User      domain.User
	SessionID string
	// Device is a fresh device token for the browser (see throttleKey).
	Device string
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
	// SSOLinked: the user is linked to the configured provider.
	SSOLinked bool
}

// Login verifies credentials, resolves permissions for the first active
// membership (if any), and creates a session. With single sign-on only
// (RUNWISP_OIDC_ONLY) it returns ErrPasswordLoginDisabled, except for the
// installation operator while an enterprise provider is paused for want of a
// license key (others get ErrOIDCNeedsLicense then) or while their account
// isn't linked to the provider. device is the browser's device token, ""
// when it has none.
//
// An account with two-factor sign-in also needs code, from the app or a
// recovery code; "" gets ErrTwoFactorRequired. The password is checked again
// along with the code, so there is no half-signed-in state to hold or steal.
func (s *Service) Login(ctx context.Context, email, pw, code, ip, ua, device string) (LoginResult, error) {
	if !s.passwordLoginOpen(ctx) {
		return LoginResult{}, ErrPasswordLoginDisabled
	}
	email = util.NormalizeEmail(email)
	// Counted by address (or the browser's device token), before the lookup,
	// so unknown addresses throttle like known ones and a 429 doesn't say
	// which have accounts.
	if err := password.Throttle(ctx, s.attempts, s.throttleKey(email, device)); err != nil {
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
	if err := s.checkSecondFactor(ctx, user.ID, code); err != nil {
		return LoginResult{}, err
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

	return LoginResult{User: user, SessionID: sid, Device: s.newDevice(email)}, nil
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

	return MeResult{
		User:        s.livePendingEmail(user),
		ActiveOrg:   active,
		Permissions: ptr.OrEmpty(sess.Permissions),
		Operator:    s.isOperator(ctx, sess),
		SSOLinked:   s.SSOLinked(user),
	}, nil
}

// ListMyOrgs reads one page of the orgs the caller is an active member of,
// by name then id, after (afterName, afterID) ("" and "" for the first
// page); q is a substring of the name. total is set on the first page only.
func (s *Service) ListMyOrgs(ctx context.Context, sess core.Session, q, afterName, afterID string, limit int) (orgs []domain.Organization, more bool, total *int, err error) {
	orgs, more, total, err = pagecursor.Read(limit, afterID == "",
		func(limit int) ([]domain.Organization, error) {
			return s.repo.ListUserOrgPage(ctx, sess.UserID, q, afterName, afterID, limit)
		},
		func(limit int) (int, error) { return s.repo.CountUserOrgs(ctx, sess.UserID, q, limit) })
	if err != nil {
		return nil, false, nil, fmt.Errorf("authsvc: my orgs: %w", err)
	}
	return orgs, more, total, nil
}

// MemberPermissions resolves userID's permissions in orgID from their active
// membership and the org's roles; member=false when they have none there.
// The per-request org check (middleware.ForOrg) calls it for any org other
// than the session's active one.
func (s *Service) MemberPermissions(ctx context.Context, userID, orgID string) ([]string, bool, error) {
	m, _, member, err := s.memberIn(ctx, userID, orgID)
	if err != nil || !member {
		return nil, false, err
	}
	roles, err := s.repo.GetRolesByOrgID(ctx, orgID)
	if err != nil {
		return nil, false, fmt.Errorf("authsvc: roles: %w", err)
	}
	return rbac.ResolvePermissions(m, roles), true, nil
}

// memberIn returns userID's active membership in orgID and the org;
// member=false when they have none there. A deleted org answers
// core.ErrOrgDeleted to its members only: anyone else learns nothing about
// an org they aren't in.
func (s *Service) memberIn(ctx context.Context, userID, orgID string) (domain.Member, domain.Organization, bool, error) {
	m, err := s.repo.GetMemberByOrgUser(ctx, orgID, userID)
	switch {
	case errors.Is(err, core.ErrNotFound):
		return domain.Member{}, domain.Organization{}, false, nil
	case err != nil:
		return domain.Member{}, domain.Organization{}, false, fmt.Errorf("authsvc: membership: %w", err)
	case m.Status != domain.MemberActive:
		return domain.Member{}, domain.Organization{}, false, nil
	}
	org, err := s.repo.GetOrganizationByID(ctx, orgID)
	switch {
	case errors.Is(err, core.ErrNotFound):
		return domain.Member{}, domain.Organization{}, false, nil
	case err != nil:
		return domain.Member{}, domain.Organization{}, false, fmt.Errorf("authsvc: org: %w", err)
	case org.Status.Gone():
		return domain.Member{}, domain.Organization{}, false, core.ErrOrgDeleted
	}
	return m, org, true, nil
}

// SetActiveOrg switches the session's active org: the one the dashboard opens
// by default and whose permissions the session caches. Returns the fresh /me
// shape.
func (s *Service) SetActiveOrg(ctx context.Context, sess core.Session, orgID string) (MeResult, error) {
	m, org, member, err := s.memberIn(ctx, sess.UserID, orgID)
	if err != nil {
		return MeResult{}, fmt.Errorf("authsvc: set active org: %w", err)
	}
	if !member {
		return MeResult{}, ErrNotMember
	}
	roles, err := s.repo.GetRolesByOrgID(ctx, orgID)
	if err != nil {
		return MeResult{}, fmt.Errorf("authsvc: set active org: roles: %w", err)
	}
	perms := rbac.ResolvePermissions(m, roles)

	if err := s.sessions.UpdateActiveOrg(ctx, sess.ID, orgID, perms); err != nil {
		return MeResult{}, fmt.Errorf("authsvc: set active org: session: %w", err)
	}
	// Best-effort: the next sign-in opens this org again.
	_ = s.repo.SetUserLastActiveOrg(ctx, sess.UserID, orgID)

	user, err := s.repo.GetUserByID(ctx, sess.UserID)
	if err != nil {
		return MeResult{}, fmt.Errorf("authsvc: set active org: user: %w", err)
	}

	return MeResult{
		User:        s.livePendingEmail(user),
		ActiveOrg:   &org,
		Permissions: perms,
		Operator:    s.isOperator(ctx, sess),
		SSOLinked:   s.SSOLinked(user),
	}, nil
}

// isOperator reports whether sess is the installation operator's own session
// (not an API token). A failed lookup only hides the instance page.
func (s *Service) isOperator(ctx context.Context, sess core.Session) bool {
	op, err := s.repo.InstallationOperator(ctx)
	return err == nil && !sess.APIToken && op != "" && op == sess.UserID
}

// permissionsForSignIn picks the org a new session opens in and resolves the
// user's permissions there: the org they last switched to while they still
// belong to it, else the first of their orgs by name; deleted orgs are
// skipped.
func (s *Service) permissionsForSignIn(ctx context.Context, user domain.User) (string, []string, error) {
	var (
		m      domain.Member
		member bool
		err    error
		orgID  = user.LastActiveOrgID
	)
	if orgID != "" {
		m, _, member, err = s.memberIn(ctx, user.ID, orgID)
		if errors.Is(err, core.ErrOrgDeleted) {
			err = nil
		}
	}
	if err == nil && !member {
		first, lerr := s.repo.ListUserOrgPage(ctx, user.ID, "", "", "", 1)
		if lerr != nil {
			return "", nil, fmt.Errorf("authsvc: orgs: %w", lerr)
		}
		if len(first) == 0 {
			return "", nil, nil
		}
		orgID = first[0].ID
		m, _, member, err = s.memberIn(ctx, user.ID, orgID)
	}
	if err != nil {
		return "", nil, fmt.Errorf("authsvc: sign-in org: %w", err)
	}
	if !member {
		return "", nil, nil
	}
	roles, err := s.repo.GetRolesByOrgID(ctx, orgID)
	if err != nil {
		return "", nil, fmt.Errorf("authsvc: roles for org %q: %w", orgID, err)
	}
	return orgID, rbac.ResolvePermissions(m, roles), nil
}

// learnDashURL records the sign-in's origin as the dashboard URL when userID
// is the instance operator (the account that claimed the setup). Owning an
// org isn't enough: with open signup anyone owns one, and a forged Host header
// would then repoint every org's email links.
func (s *Service) learnDashURL(ctx context.Context, userID string) {
	op, err := s.repo.InstallationOperator(ctx)
	if err == nil && op != "" && op == userID {
		s.dash.Learn(ctx)
	}
}
