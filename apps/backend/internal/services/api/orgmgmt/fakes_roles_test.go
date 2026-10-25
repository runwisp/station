package orgmgmt

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/runwisp/station-backend/internal/auth/magiclink"
	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/rbac"
)

func (r *fakeRepo) ListOrganizationsByUserID(_ context.Context, userID string) ([]domain.Organization, error) {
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

func (r *fakeRepo) ListMembersByUser(_ context.Context, userID string) ([]domain.Member, error) {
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

func (r *fakeRepo) GetMemberByOrgUser(_ context.Context, orgID, userID string) (domain.Member, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, m := range r.members {
		if m.OrgID == orgID && m.UserID != nil && *m.UserID == userID {
			return m, nil
		}
	}
	return domain.Member{}, core.ErrNotFound
}

func (r *fakeRepo) InsertRole(_ context.Context, role domain.Role) (domain.Role, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.roles[role.ID] = role
	return role, nil
}

func (r *fakeRepo) GetRolesByOrgID(_ context.Context, orgID string) ([]domain.Role, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []domain.Role
	for _, role := range r.roles {
		if role.OrgID == orgID {
			out = append(out, role)
		}
	}
	return out, nil
}

func (r *fakeRepo) GetRoleByID(_ context.Context, id string) (domain.Role, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	role, ok := r.roles[id]
	if !ok {
		return domain.Role{}, core.ErrNotFound
	}
	return role, nil
}

func (r *fakeRepo) GetRoleByOrgName(_ context.Context, orgID, name string) (domain.Role, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, role := range r.roles {
		if role.OrgID == orgID && role.Name == name {
			return role, nil
		}
	}
	return domain.Role{}, core.ErrNotFound
}

func (r *fakeRepo) UpdateRole(_ context.Context, role domain.Role) (domain.Role, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.roles[role.ID]; !ok {
		return domain.Role{}, core.ErrNotFound
	}
	r.roles[role.ID] = role
	return role, nil
}

func (r *fakeRepo) DeleteRole(_ context.Context, id string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.roles, id)
	return nil
}

func (r *fakeRepo) CountMembersWithRole(_ context.Context, orgID, roleID string) (int64, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	var c int64
	for _, m := range r.members {
		if m.OrgID != orgID {
			continue
		}
		for _, rid := range m.Roles {
			if rid == roleID {
				c++
				break
			}
		}
	}
	return c, nil
}

func (r *fakeRepo) GetUserByID(_ context.Context, id string) (domain.User, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	u, ok := r.users[id]
	if !ok {
		return domain.User{}, core.ErrNotFound
	}
	return u, nil
}

func (r *fakeRepo) GetUserByEmail(_ context.Context, email string) (domain.User, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	id, ok := r.usersByEmail[email]
	if !ok {
		return domain.User{}, core.ErrNotFound
	}
	return r.users[id], nil
}

func (r *fakeRepo) GetVerificationByValueHash(_ context.Context, prefix string, now time.Time) (domain.Verification, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, v := range r.verifications {
		if v.Value == prefix && v.ExpiresAt.After(now) {
			return v, nil
		}
	}
	return domain.Verification{}, core.ErrNotFound
}

func (r *fakeRepo) DeleteVerification(_ context.Context, id string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.verifications, id)
	return nil
}

// helper: seed a user
func (r *fakeRepo) addUser(u domain.User) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.users[u.ID] = u
	r.usersByEmail[u.Email] = u.ID
}

func (r *fakeRepo) GetLiveVerificationByIdentifier(_ context.Context, identifier string, now time.Time) (domain.Verification, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, v := range r.verifications {
		if v.Identifier == identifier && v.ExpiresAt.After(now) {
			return v, nil
		}
	}
	return domain.Verification{}, core.ErrNotFound
}

func (r *fakeRepo) CountOwners(ctx context.Context, orgID string, ownerRoles []string, limit int) (int, error) {
	members, _ := r.ListMembersByOrgID(ctx, orgID)
	n := 0
	for _, m := range members {
		if m.Status != domain.MemberActive || n >= limit {
			continue
		}
		if slices.Contains(m.Permissions, "*") || slices.ContainsFunc(m.Roles, func(id string) bool { return slices.Contains(ownerRoles, id) }) {
			n++
		}
	}
	return n, nil
}

func (r *fakeRepo) CountActiveMembers(ctx context.Context, orgID string, limit int) (int, error) {
	members, _ := r.ListMembersByOrgID(ctx, orgID)
	n := 0
	for _, m := range members {
		if m.Status == domain.MemberActive && n < limit {
			n++
		}
	}
	return n, nil
}

func (r *fakeRepo) ListInvitesSentBy(ctx context.Context, orgID, userID string) ([]domain.Member, error) {
	members, _ := r.ListMembersByOrgID(ctx, orgID)
	var out []domain.Member
	for _, m := range members {
		if m.Status == domain.MemberInvited && m.InvitedBy != nil && *m.InvitedBy == userID {
			out = append(out, m)
		}
	}
	return out, nil
}

func (r *fakeRepo) ListMembersWithRole(ctx context.Context, orgID, roleID string) ([]domain.Member, error) {
	members, _ := r.ListMembersByOrgID(ctx, orgID)
	var out []domain.Member
	for _, m := range members {
		if slices.Contains(m.Roles, roleID) {
			out = append(out, m)
		}
	}
	return out, nil
}

func (r *fakeRepo) RoleHolderCounts(ctx context.Context, orgID string, roleIDs []string) (map[string]domain.RoleHolders, error) {
	members, _ := r.ListMembersByOrgID(ctx, orgID)
	out := map[string]domain.RoleHolders{}
	for _, m := range members {
		for _, id := range m.Roles {
			if !slices.Contains(roleIDs, id) {
				continue
			}
			h := out[id]
			h.Members++
			if m.Status == domain.MemberInvited {
				h.Invited++
			}
			out[id] = h
		}
	}
	return out, nil
}

func (r *fakeRepo) ListRolePage(ctx context.Context, orgID, q, after string, limit int) ([]domain.Role, error) {
	roles, _ := r.GetRolesByOrgID(ctx, orgID)
	slices.SortFunc(roles, func(a, b domain.Role) int { return strings.Compare(a.Name, b.Name) })
	var out []domain.Role
	for _, role := range roles {
		if role.Name <= after || !strings.Contains(strings.ToLower(role.Name+" "+role.Description), strings.ToLower(q)) {
			continue
		}
		if len(out) < limit {
			out = append(out, role)
		}
	}
	return out, nil
}

func (r *fakeRepo) CountRoles(ctx context.Context, orgID, q string, limit int) (int, error) {
	rows, err := r.ListRolePage(ctx, orgID, q, "", limit)
	return len(rows), err
}

// ListMyInvitePage walks the fake's invites in id order the way the SQL does:
// active org, live invite link.
func (r *fakeRepo) ListMyInvitePage(ctx context.Context, email string, now time.Time, after string, limit int) ([]domain.MyInvite, error) {
	r.mu.Lock()
	var members []domain.Member
	for _, m := range r.members {
		if m.Status == domain.MemberInvited && m.InvitedEmail != nil && *m.InvitedEmail == email && m.ID > after {
			members = append(members, m)
		}
	}
	r.mu.Unlock()
	slices.SortFunc(members, func(a, b domain.Member) int { return strings.Compare(a.ID, b.ID) })
	out := []domain.MyInvite{}
	for _, m := range members {
		v, err := r.GetLiveVerificationByIdentifier(ctx, magiclink.OrgInviteIdentifier(m.OrgID, email), now)
		if err != nil {
			continue
		}
		org, err := r.GetOrganizationByID(ctx, m.OrgID)
		if err != nil || org.Status != domain.OrgActive {
			continue
		}
		out = append(out, domain.MyInvite{ID: m.ID, OrgID: org.ID, OrgName: org.Name, ExpiresAt: v.ExpiresAt})
		if len(out) == limit {
			break
		}
	}
	return out, nil
}

func (r *fakeRepo) CountMyInvites(ctx context.Context, email string, now time.Time, limit int) (int, error) {
	rows, err := r.ListMyInvitePage(ctx, email, now, "", limit)
	return len(rows), err
}

// CountOwnedOrgs mirrors the SQL: active memberships resolving to `*`.
func (r *fakeRepo) CountOwnedOrgs(ctx context.Context, userID string, limit int) (int, error) {
	ms, _ := r.ListMembersByUser(ctx, userID)
	n := 0
	for _, m := range ms {
		roles, _ := r.GetRolesByOrgID(ctx, m.OrgID)
		if n < limit && m.Status == domain.MemberActive && slices.Contains(rbac.ResolvePermissions(m, roles), "*") {
			n++
		}
	}
	return n, nil
}
