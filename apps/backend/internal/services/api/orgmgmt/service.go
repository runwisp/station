// Package orgmgmt holds the api module's organization, member, and role
// use-cases. Together they form the platform's tenancy story: signed-in users
// create orgs, invite teammates by email, and manage role-based permissions.
//
// Hard rule 1 (AGENTS.md): handlers under handlers/{orgs,members,invites,roles}
// never import internal/db. They go through the Repo interface defined here.
package orgmgmt

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/runwisp/station-backend/internal/auth/password"
	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/platform/config"
	"github.com/runwisp/station-backend/internal/platform/dashurl"
	"github.com/runwisp/station-backend/internal/platform/timex"
)

// Sentinel errors returned by orgmgmt operations. Handlers map them to HTTP
// status codes; tests assert against them via errors.Is.
var (
	ErrOrgNotFound         = errors.New("orgmgmt: organization not found")
	ErrMemberNotFound      = errors.New("orgmgmt: member not found")
	ErrRoleNotFound        = errors.New("orgmgmt: role not found")
	ErrRoleNameTaken       = errors.New("orgmgmt: role name already in use")
	ErrInvalidPermission   = errors.New("orgmgmt: invalid permission string")
	ErrRoleStillAssigned   = errors.New("orgmgmt: role is still assigned to members")
	ErrAlreadyMember       = errors.New("orgmgmt: user is already a member")
	ErrSelfEdit            = errors.New("orgmgmt: cannot modify your own membership")
	ErrLastOwner           = errors.New("orgmgmt: an organization keeps at least one owner")
	ErrNotOwner            = errors.New("orgmgmt: only an owner can do this")
	ErrWrongPassword       = errors.New("orgmgmt: password is incorrect")
	ErrSignInTooOld        = errors.New("orgmgmt: sign in again to do this")
	ErrInvalidInviteToken  = errors.New("orgmgmt: invalid or expired invite token")
	ErrInviteEmailMismatch = errors.New("orgmgmt: signed-in email does not match invite")
	ErrNotInvited          = errors.New("orgmgmt: member has no pending invite")
	ErrInviteLimited       = errors.New("orgmgmt: too many invites")
	ErrOrgLimit            = errors.New("orgmgmt: org limit reached")
	ErrRoleLimit           = errors.New("orgmgmt: too many roles")
	ErrMemberLimit         = errors.New("orgmgmt: too many members")
	ErrAPITokenLimit       = errors.New("orgmgmt: too many api tokens")
	ErrProvisioningFailed  = errors.New("orgmgmt: org provisioning failed")
	ErrAPITokenNotFound    = errors.New("orgmgmt: api token not found")
	ErrPermissionNotHeld   = errors.New("orgmgmt: permission not held by the caller")
	ErrAPITokenCreator     = errors.New("orgmgmt: an api token cannot create api tokens")
	// ErrUnlicensed refuses a licensed feature (custom roles, per-member
	// permissions) without a license in force.
	ErrUnlicensed = errors.New("orgmgmt: needs a license")
)

// Sender is the subset of magiclink.Sender used by orgmgmt for invite flows.
type Sender interface {
	SendOrgInvite(ctx context.Context, orgID, orgName, email, dashURL string, loc *time.Location) (string, error)
	ReissueOrgInvite(ctx context.Context, orgID, email string) (string, error)
	RevokeOrgInvite(ctx context.Context, orgID, email string) error
	VerifyTokenForIdentifier(identifier, fullToken string, expiresAt, now time.Time) error
}

// Service is the orgmgmt use-case façade.
type Service struct {
	repo        Repo
	sessions    core.SessionStore
	sender      Sender
	provisioner core.OrgProvisioner
	publisher   core.EventPublisher
	clock       timex.Clock
	cfg         config.AuthConfig
	dash        *dashurl.URL
	logger      *slog.Logger
	audit       core.AuditRecorder // nil: changes are not audited (see SetAudit)
	// license unlocks custom roles and per-member permissions (SetLicense);
	// nil has none in force.
	license core.License
	// ssoTokenWindow > 0 pauses the API tokens of a single sign-on user the
	// provider hasn't vouched for within it (see SetSSOTokenWindow).
	ssoTokenWindow time.Duration
	// attempts throttles password checks per account and invite emails per
	// org (SetPasswordLimiter); nil never throttles.
	attempts password.AttemptLimiter
	// orgsPerUser > 0 caps the orgs one user owns (SetOrgsPerUser).
	orgsPerUser int
}

// Bounds on an org's roles, members (pending invites included) and
// unexpired API tokens. The member cap also bounds the owner and role-holder
// counts, which scan the org's members.
const (
	maxOrgRoles     = 100
	maxOrgMembers   = 10_000
	maxOrgAPITokens = 500
)

// SetLicense sets the license that unlocks custom roles and per-member
// permissions. Call it once, before the listener serves.
func (s *Service) SetLicense(l core.License) { s.license = l }

// has reports whether the license in force unlocks g. Without one, an org has
// only its default roles: creating or editing roles and giving a member
// permissions of their own are refused. Whatever a license left behind keeps
// working and can still be taken away.
func (s *Service) has(g core.Grant) bool { return s.license != nil && s.license.Status().Has(g) }

// SetOrgsPerUser caps how many orgs one user may own when creating another;
// 0 (the default) never caps. Call it once, before the listener serves.
func (s *Service) SetOrgsPerUser(n int) { s.orgsPerUser = n }

// SetPasswordLimiter throttles the password re-checks before destructive
// changes per account (see password.Throttle), and invites per org
// (maxInvites). Call it once, before the listener serves.
func (s *Service) SetPasswordLimiter(l password.AttemptLimiter) { s.attempts = l }

// SetSSOTokenWindow makes the API tokens of users linked to the single
// sign-on provider work only within d of the provider last vouching for them.
// Call it once, before the listener serves; 0 (the default) never pauses.
func (s *Service) SetSSOTokenWindow(d time.Duration) { s.ssoTokenWindow = d }

// New constructs a Service. publisher announces deleted orgs
// (events.org.{orgId}.deleted); nil publishes nothing.
func New(
	repo Repo,
	sessions core.SessionStore,
	sender Sender,
	provisioner core.OrgProvisioner,
	publisher core.EventPublisher,
	clock timex.Clock,
	cfg config.AuthConfig,
	dash *dashurl.URL,
	logger *slog.Logger,
) *Service {
	return &Service{
		repo:        repo,
		sessions:    sessions,
		sender:      sender,
		provisioner: provisioner,
		publisher:   publisher,
		clock:       clock,
		cfg:         cfg,
		dash:        dash,
		logger:      logger,
	}
}

// notFoundAs is sentinel when err is core.ErrNotFound, else err named by op.
func notFoundAs(err, sentinel error, op string) error {
	if errors.Is(err, core.ErrNotFound) {
		return sentinel
	}
	return fmt.Errorf("orgmgmt: %s: %w", op, err)
}
