package orgshandlers_test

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

func (r *fullRepo) InsertRole(_ context.Context, role domain.Role) (domain.Role, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.roles[role.ID] = role
	return role, nil
}

func (r *fullRepo) GetRolesByOrgID(_ context.Context, orgID string) ([]domain.Role, error) {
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

func (r *fullRepo) GetRoleByID(_ context.Context, id string) (domain.Role, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	role, ok := r.roles[id]
	if !ok {
		return domain.Role{}, errNotFound
	}
	return role, nil
}

func (r *fullRepo) GetRoleByOrgName(_ context.Context, orgID, name string) (domain.Role, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, role := range r.roles {
		if role.OrgID == orgID && role.Name == name {
			return role, nil
		}
	}
	return domain.Role{}, errNotFound
}

func (r *fullRepo) UpdateRole(_ context.Context, role domain.Role) (domain.Role, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.roles[role.ID]; !ok {
		return domain.Role{}, errNotFound
	}
	r.roles[role.ID] = role
	return role, nil
}

func (r *fullRepo) DeleteRole(_ context.Context, id string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.roles, id)
	return nil
}

func (r *fullRepo) CountMembersWithRole(_ context.Context, orgID, roleID string) (int64, error) {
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

func (r *fullRepo) InsertVerification(_ context.Context, v domain.Verification) (domain.Verification, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.verifications[v.ID] = v
	return v, nil
}

func (r *fullRepo) GetVerificationByValue(_ context.Context, identifier, value string, now time.Time) (domain.Verification, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, v := range r.verifications {
		if v.Identifier == identifier && v.Value == value && v.ExpiresAt.After(now) {
			return v, nil
		}
	}
	return domain.Verification{}, errNotFound
}

func (r *fullRepo) DeleteVerification(_ context.Context, id string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.verifications, id)
	return nil
}

func (r *fullRepo) DeleteVerificationsByIdentifier(_ context.Context, identifier string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	for id, v := range r.verifications {
		if v.Identifier == identifier {
			delete(r.verifications, id)
		}
	}
	return nil
}

func (r *fullRepo) DeleteExpiredVerifications(_ context.Context, now time.Time) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	for id, v := range r.verifications {
		if !v.ExpiresAt.After(now) {
			delete(r.verifications, id)
		}
	}
	return nil
}

func (r *fullRepo) GetVerificationByValueHash(_ context.Context, prefix string, now time.Time) (domain.Verification, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, v := range r.verifications {
		if v.Value == prefix && v.ExpiresAt.After(now) {
			return v, nil
		}
	}
	return domain.Verification{}, errNotFound
}

func (r *fullRepo) GetLiveVerificationByIdentifier(_ context.Context, identifier string, now time.Time) (domain.Verification, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, v := range r.verifications {
		if v.Identifier == identifier && v.ExpiresAt.After(now) {
			return v, nil
		}
	}
	return domain.Verification{}, core.ErrNotFound
}

func (r *fullRepo) CountOwners(ctx context.Context, orgID string, ownerRoles []string, limit int) (int, error) {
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

func (r *fullRepo) CountActiveMembers(ctx context.Context, orgID string, limit int) (int, error) {
	members, _ := r.ListMembersByOrgID(ctx, orgID)
	n := 0
	for _, m := range members {
		if m.Status == domain.MemberActive && n < limit {
			n++
		}
	}
	return n, nil
}

func (r *fullRepo) ListInvitesSentBy(ctx context.Context, orgID, userID string) ([]domain.Member, error) {
	members, _ := r.ListMembersByOrgID(ctx, orgID)
	var out []domain.Member
	for _, m := range members {
		if m.Status == domain.MemberInvited && m.InvitedBy != nil && *m.InvitedBy == userID {
			out = append(out, m)
		}
	}
	return out, nil
}

