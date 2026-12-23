package platformfake

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/runwisp/station-backend/internal/auth/magiclink"
	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/rbac"
)

func (r *Repo) InsertMember(_ context.Context, m domain.Member) (domain.Member, error) {
	return insert(r, r.Members, m.ID, m)
}

func (r *Repo) GetMemberByID(_ context.Context, id string) (domain.Member, error) {
	return get(r, r.Members, id)
}

func (r *Repo) UpdateMember(_ context.Context, m domain.Member) (domain.Member, error) {
	err := update(r, r.Members, m.ID, func(old *domain.Member) {
		m.InvitedBy = old.InvitedBy // the query leaves it alone
		*old = m
	})
	return m, err
}

func (r *Repo) DeleteMember(_ context.Context, id string) error {
	return remove(r, r.Members, func(m domain.Member) bool { return m.ID == id })
}

func (r *Repo) GetMemberByOrgUser(_ context.Context, orgID, userID string) (domain.Member, error) {
	return first(r, r.Members, func(m domain.Member) bool { return m.OrgID == orgID && is(m.UserID, userID) })
}

func (r *Repo) GetMemberByOrgEmail(_ context.Context, orgID, email string) (domain.Member, error) {
	return first(r, r.Members, func(m domain.Member) bool { return m.OrgID == orgID && is(m.InvitedEmail, email) })
}

func is(p *string, v string) bool { return p != nil && *p == v }

func (r *Repo) membersOf(userID string) []domain.Member {
	return list(r, r.Members, func(m domain.Member) bool { return is(m.UserID, userID) })
}

func (r *Repo) ListMembersByUser(_ context.Context, userID string) ([]domain.Member, error) {
	return r.membersOf(userID), nil
}

func (r *Repo) ListMembersByOrgID(_ context.Context, orgID string) ([]domain.Member, error) {
	return list(r, r.Members, func(m domain.Member) bool { return m.OrgID == orgID }), nil
}

func (r *Repo) ListMemberPage(_ context.Context, orgID string, f domain.MemberListFilter) ([]domain.MemberListItem, error) {
	members := list(r, r.Members, func(m domain.Member) bool {
		return m.OrgID == orgID && m.ID > f.After && (f.Role == "" || slices.Contains(m.Roles, f.Role))
	})
	var out []domain.MemberListItem
	for _, m := range page(members, f.Limit) {
		it := domain.MemberListItem{Member: m}
		if m.UserID != nil {
			if u, err := get(r, r.Users, *m.UserID); err == nil {
				it.User = &u
			}
		}
		out = append(out, it)
	}
	return out, nil
}

func (r *Repo) CountMembers(ctx context.Context, orgID string, f domain.MemberListFilter, limit int) (int, error) {
	f.After, f.Limit = "", limit
	rows, err := r.ListMemberPage(ctx, orgID, f)
	return len(rows), err
}

func (r *Repo) CountOwners(_ context.Context, orgID string, ownerRoles []string, limit int) (int, error) {
	owners := list(r, r.Members, func(m domain.Member) bool {
		return m.OrgID == orgID && m.Status == domain.MemberActive && (slices.Contains(m.Permissions, "*") ||
			slices.ContainsFunc(m.Roles, func(id string) bool { return slices.Contains(ownerRoles, id) }))
	})
	return min(len(owners), limit), nil
}

func (r *Repo) CountActiveMembers(_ context.Context, orgID string, limit int) (int, error) {
	active := list(r, r.Members, func(m domain.Member) bool { return m.OrgID == orgID && m.Status == domain.MemberActive })
	return min(len(active), limit), nil
}

func (r *Repo) ListInvitesSentBy(_ context.Context, orgID, userID string) ([]domain.Member, error) {
	return list(r, r.Members, func(m domain.Member) bool {
		return m.OrgID == orgID && m.Status == domain.MemberInvited && is(m.InvitedBy, userID)
	}), nil
}

func (r *Repo) ListMembersWithRole(_ context.Context, orgID, roleID string) ([]domain.Member, error) {
	return list(r, r.Members, func(m domain.Member) bool { return m.OrgID == orgID && slices.Contains(m.Roles, roleID) }), nil
}

func (r *Repo) CountMembersWithRole(ctx context.Context, orgID, roleID string) (int64, error) {
	rows, err := r.ListMembersWithRole(ctx, orgID, roleID)
	return int64(len(rows)), err
}

// CountOwnedOrgs mirrors the SQL: active memberships resolving to `*`.
func (r *Repo) CountOwnedOrgs(ctx context.Context, userID string, limit int) (int, error) {
	n := 0
	for _, m := range r.membersOf(userID) {
		roles, _ := r.GetRolesByOrgID(ctx, m.OrgID)
		if m.Status == domain.MemberActive && slices.Contains(rbac.ResolvePermissions(m, roles), "*") {
			n++
		}
	}
	return min(n, limit), nil
}

// ListMyInvitePage walks the invites in id order the way the SQL does: active
// org, live invite link.
func (r *Repo) ListMyInvitePage(ctx context.Context, email string, now time.Time, after string, limit int) ([]domain.MyInvite, error) {
	out := []domain.MyInvite{}
	for _, m := range list(r, r.Members, func(m domain.Member) bool {
		return m.Status == domain.MemberInvited && is(m.InvitedEmail, email) && m.ID > after
	}) {
		v, err := r.GetLiveVerificationByIdentifier(ctx, magiclink.OrgInviteIdentifier(m.OrgID, email), now)
		if err != nil {
			continue
		}
		org, err := get(r, r.Orgs, m.OrgID)
		if err != nil || org.Status != domain.OrgActive {
			continue
		}
		out = append(out, domain.MyInvite{ID: m.ID, OrgID: org.ID, OrgName: org.Name, ExpiresAt: v.ExpiresAt})
	}
	return page(out, limit), nil
}

func (r *Repo) CountMyInvites(ctx context.Context, email string, now time.Time, limit int) (int, error) {
	rows, err := r.ListMyInvitePage(ctx, email, now, "", limit)
	return len(rows), err
}

// ---------- roles ----------

func (r *Repo) InsertRole(_ context.Context, role domain.Role) (domain.Role, error) {
	return insert(r, r.Roles, role.ID, role)
}

func (r *Repo) GetRoleByID(_ context.Context, id string) (domain.Role, error) {
	return get(r, r.Roles, id)
}

func (r *Repo) GetRoleByOrgName(_ context.Context, orgID, name string) (domain.Role, error) {
	return first(r, r.Roles, func(role domain.Role) bool { return role.OrgID == orgID && role.Name == name })
}

func (r *Repo) GetRolesByOrgID(_ context.Context, orgID string) ([]domain.Role, error) {
	return list(r, r.Roles, func(role domain.Role) bool { return role.OrgID == orgID }), nil
}

func (r *Repo) UpdateRole(_ context.Context, role domain.Role) (domain.Role, error) {
	return replace(r, r.Roles, role.ID, role)
}

func (r *Repo) DeleteRole(_ context.Context, id string) error {
	return remove(r, r.Roles, func(role domain.Role) bool { return role.ID == id })
}

func (r *Repo) RoleHolderCounts(_ context.Context, orgID string, roleIDs []string) (map[string]domain.RoleHolders, error) {
	out := map[string]domain.RoleHolders{}
	for _, m := range list(r, r.Members, func(m domain.Member) bool { return m.OrgID == orgID }) {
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

func (r *Repo) ListRolePage(_ context.Context, orgID, q, after string, limit int) ([]domain.Role, error) {
	rows := list(r, r.Roles, func(role domain.Role) bool {
		return role.OrgID == orgID && role.Name > after &&
			strings.Contains(strings.ToLower(role.Name+" "+role.Description), strings.ToLower(q))
	})
	slices.SortFunc(rows, func(a, b domain.Role) int { return strings.Compare(a.Name, b.Name) })
	return page(rows, limit), nil
}

func (r *Repo) CountRoles(ctx context.Context, orgID, q string, limit int) (int, error) {
	rows, err := r.ListRolePage(ctx, orgID, q, "", limit)
	return len(rows), err
}
