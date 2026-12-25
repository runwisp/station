package orgmgmt

import (
	"context"
	"time"

	platformrepo "github.com/runwisp/station-backend/internal/db/platform/repo"
	"github.com/runwisp/station-backend/internal/domain"
)

// Repo is the platform-DB surface the orgmgmt service depends on. The
// production binding is *Adapter (wraps *platformrepo.Repo); tests substitute
// a map-backed fake.
type Repo interface {
	// Transactional wrapper. fn receives a Repo bound to a single SQL
	// transaction; it commits if fn returns nil. fn may run more than once (a
	// retried serialization failure), so it resets any state it builds
	// outside itself.
	RunInTx(ctx context.Context, fn func(Repo) error) error

	// Organizations.
	InsertOrganization(ctx context.Context, org domain.Organization) (domain.Organization, error)
	GetOrganizationByID(ctx context.Context, id string) (domain.Organization, error)
	FindProvisioningOrganization(ctx context.Context, name, userID string) (domain.Organization, error)
	UpdateOrganization(ctx context.Context, org domain.Organization) (domain.Organization, error)
	SetOrganizationStatus(ctx context.Context, id string, status domain.OrgStatus, updatedAt time.Time) error

	// Members.
	InsertMember(ctx context.Context, m domain.Member) (domain.Member, error)
	CountOwners(ctx context.Context, orgID string, ownerRoles []string, limit int) (int, error)
	CountActiveMembers(ctx context.Context, orgID string, limit int) (int, error)
	ListInvitesSentBy(ctx context.Context, orgID, userID string) ([]domain.Member, error)
	ListMembersWithRole(ctx context.Context, orgID, roleID string) ([]domain.Member, error)
	RoleHolderCounts(ctx context.Context, orgID string, roleIDs []string) (map[string]domain.RoleHolders, error)
	ListMemberPage(ctx context.Context, orgID string, f domain.MemberListFilter) ([]domain.MemberListItem, error)
	CountMembers(ctx context.Context, orgID string, f domain.MemberListFilter, limit int) (int, error)
	ListMembersByUser(ctx context.Context, userID string) ([]domain.Member, error)
	CountOwnedOrgs(ctx context.Context, userID string, limit int) (int, error)
	GetMemberByID(ctx context.Context, id string) (domain.Member, error)
	GetMemberByOrgUser(ctx context.Context, orgID, userID string) (domain.Member, error)
	GetMemberByOrgEmail(ctx context.Context, orgID, email string) (domain.Member, error)
	ListMyInvitePage(ctx context.Context, email string, now time.Time, after string, limit int) ([]domain.MyInvite, error)
	CountMyInvites(ctx context.Context, email string, now time.Time, limit int) (int, error)
	UpdateMember(ctx context.Context, m domain.Member) (domain.Member, error)
	DeleteMember(ctx context.Context, id string) error

	// Roles.
	InsertRole(ctx context.Context, r domain.Role) (domain.Role, error)
	GetRolesByOrgID(ctx context.Context, orgID string) ([]domain.Role, error)
	ListRolePage(ctx context.Context, orgID, q, after string, limit int) ([]domain.Role, error)
	CountRoles(ctx context.Context, orgID, q string, limit int) (int, error)
	GetRoleByID(ctx context.Context, id string) (domain.Role, error)
	GetRoleByOrgName(ctx context.Context, orgID, name string) (domain.Role, error)
	UpdateRole(ctx context.Context, r domain.Role) (domain.Role, error)
	DeleteRole(ctx context.Context, id string) error
	CountMembersWithRole(ctx context.Context, orgID, roleID string) (int64, error)

	// Users (for invite-accept email match, member-list expansion and account
	// deletion).
	GetUserByID(ctx context.Context, id string) (domain.User, error)
	GetUserByEmail(ctx context.Context, email string) (domain.User, error)
	DeleteUser(ctx context.Context, id string) error
	CountUsers(ctx context.Context) (int64, error)
	// InstallationOperator is the ID of the account that runs the station, ""
	// when none.
	InstallationOperator(ctx context.Context) (string, error)

	// API tokens.
	InsertAPIToken(ctx context.Context, t domain.APIToken) (domain.APIToken, error)
	ListAPITokenPage(ctx context.Context, orgID, after string, limit int) ([]domain.APIToken, error)
	CountAPITokens(ctx context.Context, orgID string, limit int) (int, error)
	CountLiveAPITokens(ctx context.Context, orgID string, now time.Time, limit int) (int, error)
	DeleteExpiredAPITokens(ctx context.Context, orgID string, now time.Time) error
	ListAPITokensByCreator(ctx context.Context, orgID, userID string) ([]domain.APIToken, error)
	GetAPIToken(ctx context.Context, orgID, id string) (domain.APIToken, error)
	GetAPITokenByHash(ctx context.Context, hash string) (domain.APIToken, error)
	// UserOIDCStanding: whether the user is linked to the single sign-on
	// provider, and when it last vouched for them (nil: never, or refused).
	UserOIDCStanding(ctx context.Context, userID string) (linked bool, checkedAt *time.Time, err error)
	TouchAPITokenLastUsed(ctx context.Context, id string, at time.Time) error
	DeleteAPIToken(ctx context.Context, orgID, id string) error
	DeleteAPITokensByCreator(ctx context.Context, orgID, userID string) error
	ClearSessionPermissionsForOrg(ctx context.Context, userID, orgID string) error
	RefreshSessionPermissionsForOrg(ctx context.Context, userID, orgID string, perms []string) error
	DeleteAPITokensByOrg(ctx context.Context, orgID string) error
	DeleteAPITokensByCreatorAll(ctx context.Context, userID string) error

	// Verifications (invite tokens).
	GetVerificationByValueHash(ctx context.Context, valueHash string, now time.Time) (domain.Verification, error)
	GetLiveVerificationByIdentifier(ctx context.Context, identifier string, now time.Time) (domain.Verification, error)
	DeleteVerification(ctx context.Context, id string) error
}

// Adapter is the production Repo implementation. It embeds *platformrepo.Repo
// so the bulk of the methods are inherited and only RunInTx needs to bridge
// the closure signature.
type Adapter struct {
	*platformrepo.Repo
}

// NewAdapter wraps a platformrepo.Repo to satisfy the orgmgmt.Repo interface.
func NewAdapter(r *platformrepo.Repo) *Adapter {
	return &Adapter{Repo: r}
}

// RunInTx adapts the platformrepo signature to the service-local Repo type.
func (a *Adapter) RunInTx(ctx context.Context, fn func(Repo) error) error {
	return a.Repo.RunInTx(ctx, func(tx *platformrepo.Repo) error {
		return fn(&Adapter{Repo: tx})
	})
}
