package orgmgmt

import (
	"context"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/testutil"
)

// fakeRepo is a map-backed Repo. RunInTx is a no-op (no real isolation), which
// is fine for service-level tests.
type fakeRepo struct {
	mu            sync.Mutex
	orgs          map[string]domain.Organization
	users         map[string]domain.User
	members       map[string]domain.Member
	roles         map[string]domain.Role
	verifications map[string]domain.Verification
	usersByEmail  map[string]string
	apiTokens     map[string]domain.APIToken
	// sessions shares the session rows the real repo writes in the platform DB.
	sessions *testutil.Sessions
	// oidcCheckedAt marks a user linked to single sign-on, with when the
	// provider last vouched for them (nil: it refused).
	oidcCheckedAt map[string]*time.Time
	// beforeTx, when set, runs at the start of RunInTx: a write another
	// request commits while this one is between its checks and its tx.
	beforeTx func()
}

func (r *fakeRepo) ClearSessionPermissionsForOrg(ctx context.Context, userID, orgID string) error {
	if r.sessions == nil {
		return nil
	}
	return r.sessions.RefreshPermissionsForOrg(ctx, userID, orgID, nil)
}

func (r *fakeRepo) RefreshSessionPermissionsForOrg(ctx context.Context, userID, orgID string, perms []string) error {
	if r.sessions == nil {
		return nil
	}
	return r.sessions.RefreshPermissionsForOrg(ctx, userID, orgID, perms)
}

func newFakeRepo() *fakeRepo {
	return &fakeRepo{
		orgs:          map[string]domain.Organization{},
		users:         map[string]domain.User{},
		members:       map[string]domain.Member{},
		roles:         map[string]domain.Role{},
		verifications: map[string]domain.Verification{},
		usersByEmail:  map[string]string{},
		apiTokens:     map[string]domain.APIToken{},
	}
}

func (r *fakeRepo) RunInTx(ctx context.Context, fn func(Repo) error) error {
	if r.beforeTx != nil {
		r.beforeTx()
	}
	return fn(r)
}

func (r *fakeRepo) InsertOrganization(_ context.Context, o domain.Organization) (domain.Organization, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.orgs[o.ID] = o
	return o, nil
}

func (r *fakeRepo) GetOrganizationByID(_ context.Context, id string) (domain.Organization, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	o, ok := r.orgs[id]
	if !ok {
		return domain.Organization{}, core.ErrNotFound
	}
	return o, nil
}

func (r *fakeRepo) UpdateOrganization(_ context.Context, o domain.Organization) (domain.Organization, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.orgs[o.ID]; !ok {
		return domain.Organization{}, core.ErrNotFound
	}
	r.orgs[o.ID] = o
	return o, nil
}

func (r *fakeRepo) FindProvisioningOrganization(_ context.Context, name, userID string) (domain.Organization, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, o := range r.orgs {
		if o.Name != name || o.Status != domain.OrgProvisioning {
			continue
		}
		for _, m := range r.members {
			if m.OrgID == o.ID && m.UserID != nil && *m.UserID == userID && m.Status == domain.MemberActive {
				return o, nil
			}
		}
	}
	return domain.Organization{}, core.ErrNotFound
}

// countOrganizationsByName is a test helper: how many orgs carry name.
func (r *fakeRepo) countOrganizationsByName(_ context.Context, name string) (int64, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	var c int64
	for _, o := range r.orgs {
		if o.Name == name {
			c++
		}
	}
	return c, nil
}

func (r *fakeRepo) GetOrganizationByName(_ context.Context, name string) (domain.Organization, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, o := range r.orgs {
		if o.Name == name {
			return o, nil
		}
	}
	return domain.Organization{}, core.ErrNotFound
}

func (r *fakeRepo) SetOrganizationStatus(_ context.Context, id string, status domain.OrgStatus, updatedAt time.Time) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	o, ok := r.orgs[id]
	if !ok {
		return core.ErrNotFound
	}
	o.Status = status
	o.UpdatedAt = updatedAt
	r.orgs[id] = o
	return nil
}

func (r *fakeRepo) InsertMember(_ context.Context, m domain.Member) (domain.Member, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.members[m.ID] = m
	return m, nil
}

func (r *fakeRepo) ListMembersByOrgID(_ context.Context, orgID string) ([]domain.Member, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []domain.Member
	for _, m := range r.members {
		if m.OrgID == orgID {
			out = append(out, m)
		}
	}
	return out, nil
}

func (r *fakeRepo) ListMemberPage(_ context.Context, orgID string, f domain.MemberListFilter) ([]domain.MemberListItem, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []domain.MemberListItem
	for _, m := range r.members {
		if m.OrgID == orgID && m.ID > f.After && (f.Role == "" || slices.Contains(m.Roles, f.Role)) {
			it := domain.MemberListItem{Member: m}
			if m.UserID != nil {
				if u, ok := r.users[*m.UserID]; ok {
					it.User = &u
				}
			}
			out = append(out, it)
		}
	}
	slices.SortFunc(out, func(a, b domain.MemberListItem) int { return strings.Compare(a.Member.ID, b.Member.ID) })
	if len(out) > f.Limit {
		out = out[:f.Limit]
	}
	return out, nil
}

func (r *fakeRepo) CountMembers(ctx context.Context, orgID string, f domain.MemberListFilter, limit int) (int, error) {
	f.After, f.Limit = "", limit
	rows, err := r.ListMemberPage(ctx, orgID, f)
	return len(rows), err
}

func (r *fakeRepo) GetMemberByID(_ context.Context, id string) (domain.Member, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	m, ok := r.members[id]
	if !ok {
		return domain.Member{}, core.ErrNotFound
	}
	return m, nil
}

func (r *fakeRepo) GetMemberByOrgEmail(_ context.Context, orgID, email string) (domain.Member, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, m := range r.members {
		if m.OrgID == orgID && m.InvitedEmail != nil && *m.InvitedEmail == email {
			return m, nil
		}
	}
	return domain.Member{}, core.ErrNotFound
}

func (r *fakeRepo) UpdateMember(_ context.Context, m domain.Member) (domain.Member, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.members[m.ID]; !ok {
		return domain.Member{}, core.ErrNotFound
	}
	r.members[m.ID] = m
	return m, nil
}

func (r *fakeRepo) DeleteMember(_ context.Context, id string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.members, id)
	return nil
}
