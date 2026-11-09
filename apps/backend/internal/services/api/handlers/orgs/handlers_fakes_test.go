package orgshandlers_test

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/services/api/orgmgmt"
)

// fullRepo is a single in-memory store satisfying both authsvc.Repo and
// orgmgmt.Repo. We back it with maps and skip transactionality.
type fullRepo struct {
	mu            sync.Mutex
	users         map[string]domain.User
	usersByEmail  map[string]string
	orgs          map[string]domain.Organization
	members       map[string]domain.Member
	roles         map[string]domain.Role
	verifications map[string]domain.Verification
	apiTokens     []domain.APIToken
}

func newFullRepo() *fullRepo {
	return &fullRepo{
		users:         map[string]domain.User{},
		usersByEmail:  map[string]string{},
		orgs:          map[string]domain.Organization{},
		members:       map[string]domain.Member{},
		roles:         map[string]domain.Role{},
		verifications: map[string]domain.Verification{},
	}
}

func (r *fullRepo) RunInTx(ctx context.Context, fn func(orgmgmt.Repo) error) error {
	return fn(r)
}

func (r *fullRepo) DeleteAPITokensByCreatorAll(_ context.Context, _ string) error { return nil }

func (r *fullRepo) InsertOrganization(_ context.Context, o domain.Organization) (domain.Organization, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.orgs[o.ID] = o
	return o, nil
}

func (r *fullRepo) GetOrganizationByID(_ context.Context, id string) (domain.Organization, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	o, ok := r.orgs[id]
	if !ok {
		return domain.Organization{}, errNotFound
	}
	return o, nil
}

func (r *fullRepo) UpdateOrganization(_ context.Context, o domain.Organization) (domain.Organization, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.orgs[o.ID]; !ok {
		return domain.Organization{}, errNotFound
	}
	r.orgs[o.ID] = o
	return o, nil
}

func (r *fullRepo) FindProvisioningOrganization(_ context.Context, name, userID string) (domain.Organization, error) {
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
	return domain.Organization{}, errNotFound
}

func (r *fullRepo) SetOrganizationStatus(_ context.Context, id string, status domain.OrgStatus, updatedAt time.Time) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	o, ok := r.orgs[id]
	if !ok {
		return errNotFound
	}
	o.Status = status
	o.UpdatedAt = updatedAt
	r.orgs[id] = o
	return nil
}

func (r *fullRepo) InsertMember(_ context.Context, m domain.Member) (domain.Member, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.members[m.ID] = m
	return m, nil
}

func (r *fullRepo) ListMemberPage(_ context.Context, orgID string, f domain.MemberListFilter) ([]domain.MemberListItem, error) {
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

func (r *fullRepo) CountMembers(ctx context.Context, orgID string, f domain.MemberListFilter, limit int) (int, error) {
	f.After, f.Limit = "", limit
	rows, err := r.ListMemberPage(ctx, orgID, f)
	return len(rows), err
}

func (r *fullRepo) ListMembersByOrgID(_ context.Context, orgID string) ([]domain.Member, error) {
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

func (r *fullRepo) GetMemberByID(_ context.Context, id string) (domain.Member, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	m, ok := r.members[id]
	if !ok {
		return domain.Member{}, errNotFound
	}
	return m, nil
}

func (r *fullRepo) GetMemberByOrgEmail(_ context.Context, orgID, email string) (domain.Member, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, m := range r.members {
		if m.OrgID == orgID && m.InvitedEmail != nil && *m.InvitedEmail == email {
			return m, nil
		}
	}
	return domain.Member{}, errNotFound
}

func (r *fullRepo) UpdateMember(_ context.Context, m domain.Member) (domain.Member, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.members[m.ID]; !ok {
		return domain.Member{}, errNotFound
	}
	r.members[m.ID] = m
	return m, nil
}

func (r *fullRepo) DeleteMember(_ context.Context, id string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.members, id)
	return nil
}

var errNotFound = core.ErrNotFound

func (r *fullRepo) InsertUser(_ context.Context, u domain.User) (domain.User, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.users[u.ID] = u
	r.usersByEmail[u.Email] = u.ID
	return u, nil
}

func (r *fullRepo) InsertUserGated(ctx context.Context, u domain.User, gate func(int64) error) (domain.User, error) {
	if err := gate(int64(len(r.users))); err != nil {
		return domain.User{}, err
	}
	return r.InsertUser(ctx, u)
}

func (r *fullRepo) GetUserByID(_ context.Context, id string) (domain.User, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	u, ok := r.users[id]
	if !ok {
		return domain.User{}, errNotFound
	}
	return u, nil
}

func (r *fullRepo) GetUserByEmail(_ context.Context, email string) (domain.User, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	id, ok := r.usersByEmail[email]
	if !ok {
		return domain.User{}, errNotFound
	}
	return r.users[id], nil
}

func (r *fullRepo) UpdateUserPasswordHash(_ context.Context, _, _ string) error { return nil }

func (r *fullRepo) UpdateUserProfile(_ context.Context, _ domain.User) error { return nil }

func (r *fullRepo) UpdateUserEmailVerified(_ context.Context, id, _ string, t time.Time) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	u := r.users[id]
	v := t
	u.EmailVerifiedAt = &v
	r.users[id] = u
	return nil
}

func (r *fullRepo) ListOrganizationsByUserID(_ context.Context, userID string) ([]domain.Organization, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []domain.Organization
	for _, m := range r.members {
		if m.UserID != nil && *m.UserID == userID && m.Status == domain.MemberActive {
			// Mirror the real query: provisioning orgs are hidden from listing.
			if o, ok := r.orgs[m.OrgID]; ok && o.Status == domain.OrgActive {
				out = append(out, o)
			}
		}
	}
	return out, nil
}

func (r *fullRepo) ListMembersByUser(_ context.Context, userID string) ([]domain.Member, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []domain.Member
	for _, m := range r.members {
		if m.UserID != nil && *m.UserID == userID {
			out = append(out, m)
		}
	}
	return out, nil
}

func (r *fullRepo) GetMemberByOrgUser(_ context.Context, orgID, userID string) (domain.Member, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, m := range r.members {
		if m.OrgID == orgID && m.UserID != nil && *m.UserID == userID {
			return m, nil
		}
	}
	return domain.Member{}, errNotFound
}

func (r *fullRepo) InstallationOperator(context.Context) (string, error) { return "", nil }

func (r *fullRepo) SetUserLastActiveOrg(context.Context, string, string) error { return nil }

func (r *fullRepo) CountUsers(_ context.Context) (int64, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return int64(len(r.users)), nil
}

// fakeSessions: same as orgmgmt's, replicated here.
type fakeSessions struct {
	mu   sync.Mutex
	byID map[string]core.Session
	seq  int
}

func newFakeSessions() *fakeSessions { return &fakeSessions{byID: map[string]core.Session{}} }

func (s *fakeSessions) Create(_ context.Context, u domain.User, orgID, ip, ua string, perms []string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.seq++
	id := u.ID + ".s"
	s.byID[id] = core.Session{ID: id, UserID: u.ID, ActiveOrgID: orgID, Permissions: append([]string(nil), perms...), ExpiresAt: time.Now().Add(time.Hour)}
	return id, nil
}

func (s *fakeSessions) Lookup(_ context.Context, id string) (core.Session, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, ok := s.byID[id]
	return v, ok, nil
}

func (s *fakeSessions) Revoke(_ context.Context, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.byID, id)
	return nil
}

func (s *fakeSessions) RevokeAllForUser(_ context.Context, uid string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for k, v := range s.byID {
		if v.UserID == uid {
			delete(s.byID, k)
		}
	}
	return nil
}

func (s *fakeSessions) RefreshPermissions(_ context.Context, _ string, _ []string) error {
	return nil
}

func (s *fakeSessions) RefreshPermissionsForOrg(_ context.Context, userID, orgID string, perms []string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for k, v := range s.byID {
		if v.UserID == userID && v.ActiveOrgID == orgID {
			v.Permissions = append([]string(nil), perms...)
			s.byID[k] = v
		}
	}
	return nil
}

func (s *fakeSessions) UpdateActiveOrg(_ context.Context, id, orgID string, perms []string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	v := s.byID[id]
	v.ActiveOrgID = orgID
	v.Permissions = append([]string(nil), perms...)
	s.byID[id] = v
	return nil
}

type stubProvisioner struct {
	calls []string
	mu    sync.Mutex
}

func (p *stubProvisioner) ProvisionOrg(_ context.Context, orgID string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.calls = append(p.calls, orgID)
	return nil
}

// GetMemberByOrgUser, ListUserOrgPage and CountUserOrgs derive from
// ListMembersByUser and GetOrganizationByID, as the SQL joins them.

func (f *fullRepo) ListUserOrgPage(ctx context.Context, userID, q, afterName, afterID string, limit int) ([]domain.Organization, error) {
	ms, _ := f.ListMembersByUser(ctx, userID)
	var out []domain.Organization
	for _, m := range ms {
		org, err := f.GetOrganizationByID(ctx, m.OrgID)
		if err != nil || m.Status != domain.MemberActive || org.Status.Gone() ||
			!strings.Contains(strings.ToLower(org.Name), strings.ToLower(q)) ||
			org.Name < afterName || (org.Name == afterName && org.ID <= afterID) {
			continue
		}
		out = append(out, org)
	}
	slices.SortFunc(out, func(a, b domain.Organization) int {
		return cmp.Or(strings.Compare(a.Name, b.Name), strings.Compare(a.ID, b.ID))
	})
	return out[:min(len(out), limit)], nil
}

func (f *fullRepo) CountUserOrgs(ctx context.Context, userID, q string, limit int) (int, error) {
	rows, err := f.ListUserOrgPage(ctx, userID, q, "", "", limit)
	return len(rows), err
}

// proLicense has a Pro license in force, which custom roles need.
type proLicense struct{ core.License }

func (proLicense) Status() core.LicenseStatus { return core.LicenseStatus{Kind: "pro"} }
