package orgmgmt

import (
	"context"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/domain"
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
	sessions *fakeSessions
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

