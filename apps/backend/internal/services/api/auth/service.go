// Package authsvc holds the api module's auth use-cases.
//
// The transport layer (huma handlers in internal/services/api/handlers/auth)
// depends on Service for every auth flow; business code lives here so handlers
// stay thin. Hard rule 1 (AGENTS.md): handlers never import internal/db.
package authsvc

import (
	"context"
	"errors"
	"sync"
	"time"

	"golang.org/x/sync/singleflight"

	"github.com/runwisp/station-backend/internal/auth/password"
	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/platform/config"
	"github.com/runwisp/station-backend/internal/platform/dashurl"
	"github.com/runwisp/station-backend/internal/platform/timex"
)

// Sentinel errors are mapped to HTTP status codes by the handler layer.
var (
	ErrEmailTaken          = errors.New("authsvc: email already registered")
	ErrInvalidCredentials  = errors.New("authsvc: invalid credentials")
	ErrSignInTooOld        = errors.New("authsvc: sign in again to do this")
	ErrNotMember           = errors.New("authsvc: not a member of this organization")
	ErrInvalidToken        = errors.New("authsvc: invalid or expired token")
	ErrSignupDisabled      = errors.New("authsvc: signup is disabled")
	ErrSignupInviteOnly    = errors.New("authsvc: signup requires a valid invite")
	ErrSetupRequired       = errors.New("authsvc: the first account needs the setup link")
	ErrSetupDone           = errors.New("authsvc: the first account already exists")
	ErrEmailDeliveryFailed = errors.New("authsvc: email delivery failed")
	ErrEmailNotVerified    = errors.New("authsvc: email not verified")
	ErrPasswordTooLong     = password.ErrTooLong
)

// Repo is the subset of platform repo operations the auth service depends on.
// Defined here so tests can substitute a fake without touching the database.
type Repo interface {
	// InsertUserGated inserts u only if gate accepts the user count, read
	// under a lock that serializes concurrent gated inserts.
	InsertUserGated(ctx context.Context, u domain.User, gate func(users int64) error) (domain.User, error)
	GetUserByID(ctx context.Context, id string) (domain.User, error)
	GetUserByEmail(ctx context.Context, email string) (domain.User, error)
	UpdateUserPasswordHash(ctx context.Context, userID, hash string, now time.Time) error
	DeleteAPITokensByCreatorAll(ctx context.Context, userID string) error
	UpdateUserEmailVerified(ctx context.Context, userID, email string, verifiedAt time.Time) error
	UpdateUserProfile(ctx context.Context, u domain.User) error
	// SetUserPendingEmail stores u's pending email, unless the password is no
	// longer the one on u.
	SetUserPendingEmail(ctx context.Context, u domain.User) error
	// ApplyUserPendingEmail moves the account to its pending email, verified:
	// core.ErrNotFound when that isn't what is pending, core.ErrConflict when
	// another account has it.
	ApplyUserPendingEmail(ctx context.Context, userID, email string, image *string, now time.Time) error
	GetMemberByOrgUser(ctx context.Context, orgID, userID string) (domain.Member, error)
	ListUserOrgPage(ctx context.Context, userID, q, afterName, afterID string, limit int) ([]domain.Organization, error)
	CountUserOrgs(ctx context.Context, userID, q string, limit int) (int, error)
	GetOrganizationByID(ctx context.Context, id string) (domain.Organization, error)
	GetRolesByOrgID(ctx context.Context, orgID string) ([]domain.Role, error)
	CountUsers(ctx context.Context) (int64, error)
	SetUserLastActiveOrg(ctx context.Context, userID, orgID string) error
	// InstallationOperator is the ID of the account that claimed the setup,
	// "" when none.
	InstallationOperator(ctx context.Context) (string, error)
	GetVerificationByValueHash(ctx context.Context, valueHash string, now time.Time) (domain.Verification, error)
	TwoFactorRepo
}

// Sender is the subset of magiclink.Sender used by the auth service.
type Sender interface {
	VerifyPasswordReset(ctx context.Context, email, token string) error
	VerifyEmailToken(ctx context.Context, userID, email, token string) error
	SendPasswordReset(ctx context.Context, email, dashURL string) error
	SendEmailVerification(ctx context.Context, userID, email, dashURL string) error
	SendAccountExists(ctx context.Context, email, dashURL string) error
	SendEmailChanged(ctx context.Context, oldEmail, newEmail string, pending bool) error
	VerifyTokenForIdentifier(identifier, fullToken string, expiresAt, now time.Time) error
}

// AccessPolicy is the resolved (RUNWISP_REQUIRE_EMAIL_VERIFICATION,
// RUNWISP_SIGNUP_MODE) pair plus the underlying SMTP-enabled signal. The
// signup path consults this struct on every request: values are decided
// at boot and never change at runtime.
type AccessPolicy struct {
	RequireEmailVerification bool
	SignupMode               config.SignupMode
	SMTPEnabled              bool
}

// Service is the auth use-case façade.
type Service struct {
	repo     Repo
	sessions core.SessionStore
	sender   Sender
	clock    timex.Clock
	cfg      config.AuthConfig
	dash     *dashurl.URL
	access   AccessPolicy

	// setupToken is the random secret that authorizes the first account while
	// the instance has none (see ArmSetup). Set once before the listener
	// serves, read-only afterwards.
	setupToken string

	// oidc is the single sign-on wiring (EnableOIDC); nil when it is off.
	oidc *OIDCDeps
	// oidcChecks collapses concurrent provider checks of one session.
	oidcChecks singleflight.Group

	// attempts throttles password and two-factor checks per account and unsolicited
	// emails per address (SetPasswordLimiter, mailAllowed);
	// nil never throttles.
	attempts password.AttemptLimiter
	// mails tracks the emails sent after their request answered (see
	// mailLater); tests wait on it.
	mails sync.WaitGroup
}

// SetPasswordLimiter throttles password checks per account (see
// password.Throttle). Call it once, before the listener serves.
func (s *Service) SetPasswordLimiter(l password.AttemptLimiter) { s.attempts = l }

// New constructs a Service.
//
// access carries the resolved signup-mode + email-verification policy.
// The zero value behaves like (require=false, mode=open, smtp=false): the
// permissive default used by tests; production callers always pass the
// boot-resolved AccessPolicy.
func New(
	repo Repo,
	sessions core.SessionStore,
	sender Sender,
	clock timex.Clock,
	cfg config.AuthConfig,
	dash *dashurl.URL,
	access AccessPolicy,
) *Service {
	if access.SignupMode == "" {
		access.SignupMode = config.SignupOpen
	}
	return &Service{
		repo:     repo,
		sessions: sessions,
		sender:   sender,
		clock:    clock,
		cfg:      cfg,
		dash:     dash,
		access:   access,
	}
}

// Access returns the resolved signup and email-verification policy.
func (s *Service) Access() AccessPolicy { return s.access }
