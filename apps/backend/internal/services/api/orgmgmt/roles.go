package orgmgmt

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/platform/pagecursor"
	"github.com/runwisp/station-backend/internal/rbac"
	"github.com/runwisp/station-backend/internal/util"
)

// ListRoles reads one page of an org's roles in name order: after is the
// last name of the previous page ("" for the first), q a substring of the
// name or description. total is set on the first page only.
func (s *Service) ListRoles(ctx context.Context, orgID, q, after string, limit int) (roles []domain.Role, more bool, total *int, err error) {
	roles, more, total, err = pagecursor.Read(limit, after == "",
		func(limit int) ([]domain.Role, error) { return s.repo.ListRolePage(ctx, orgID, q, after, limit) },
		func(limit int) (int, error) { return s.repo.CountRoles(ctx, orgID, q, limit) })
	if err != nil {
		return nil, false, nil, fmt.Errorf("orgmgmt: list roles: %w", err)
	}
	return roles, more, total, nil
}

// RoleHolders counts the members holding a role.
type RoleHolders = domain.RoleHolders

// RoleMemberCounts returns who holds each of roleIDs, keyed by role ID.
func (s *Service) RoleMemberCounts(ctx context.Context, orgID string, roleIDs ...string) (map[string]RoleHolders, error) {
	counts, err := s.repo.RoleHolderCounts(ctx, orgID, roleIDs)
	if err != nil {
		return nil, fmt.Errorf("orgmgmt: role member counts: %w", err)
	}
	return counts, nil
}

// GetRole returns a single role by ID, scoped to orgID.
func (s *Service) GetRole(ctx context.Context, orgID, roleID string) (domain.Role, error) {
	role, err := s.repo.GetRoleByID(ctx, roleID)
	if err != nil {
		if errors.Is(err, core.ErrNotFound) {
			return domain.Role{}, ErrRoleNotFound
		}
		return domain.Role{}, fmt.Errorf("orgmgmt: get role: %w", err)
	}
	if role.OrgID != orgID {
		return domain.Role{}, ErrRoleNotFound
	}
	return role, nil
}

// requireNameFree returns ErrRoleNameTaken if the org already has a role called name.
func (s *Service) requireNameFree(ctx context.Context, orgID, name string) error {
	if existing, err := s.repo.GetRoleByOrgName(ctx, orgID, name); err == nil && existing.ID != "" {
		return ErrRoleNameTaken
	}
	return nil
}

// CreateRole inserts a new role for orgID. The role can't carry permissions
// the caller doesn't hold. Needs a license.
func (s *Service) CreateRole(ctx context.Context, sess core.Session, orgID, name, description string, perms []string) (domain.Role, error) {
	if !s.has(core.GrantCustomRoles) {
		return domain.Role{}, ErrUnlicensed
	}
	if err := validatePermissions(perms); err != nil {
		return domain.Role{}, err
	}
	if err := requireHeld(sess, perms); err != nil {
		return domain.Role{}, err
	}

	if err := s.requireNameFree(ctx, orgID, name); err != nil {
		return domain.Role{}, err
	}
	if roles, err := s.repo.GetRolesByOrgID(ctx, orgID); err != nil {
		return domain.Role{}, fmt.Errorf("orgmgmt: create role: %w", err)
	} else if len(roles) >= maxOrgRoles {
		return domain.Role{}, ErrRoleLimit
	}

	now := s.clock.Now().UTC()
	role := domain.Role{
		ID:          util.NewULID(),
		OrgID:       orgID,
		Name:        name,
		Description: description,
		Permissions: defaultStringSlice(perms),
		UpdatedAt:   now,
	}
	created, err := s.repo.InsertRole(ctx, role)
	if err != nil {
		return domain.Role{}, fmt.Errorf("orgmgmt: create role: %w", err)
	}
	s.recordRole(ctx, orgID, "role.create", created)
	return created, nil
}

// UpdateRole rewrites name + description + permissions on an existing role.
// All members holding the role get their cached session permissions
// recomputed, and a member whose effective permissions shrink loses the API
// tokens in this org that exceed them (tokens bake their grants at mint time).
// Refuses a role the caller holds (editing it would be a self-edit) and old
// or new permissions above the caller's own. Needs a license.
func (s *Service) UpdateRole(ctx context.Context, sess core.Session, orgID, roleID, name, description string, perms []string) (domain.Role, error) {
	if !s.has(core.GrantCustomRoles) {
		return domain.Role{}, ErrUnlicensed
	}
	if err := validatePermissions(perms); err != nil {
		return domain.Role{}, err
	}

	role, err := s.GetRole(ctx, orgID, roleID)
	if err != nil {
		return domain.Role{}, err
	}
	if err := requireHeld(sess, role.Permissions); err != nil {
		return domain.Role{}, err
	}
	if err := requireHeld(sess, perms); err != nil {
		return domain.Role{}, err
	}
	switch own, err := s.repo.GetMemberByOrgUser(ctx, orgID, sess.UserID); {
	case err == nil && slices.Contains(own.Roles, roleID):
		return domain.Role{}, ErrSelfEdit
	case err != nil && !errors.Is(err, core.ErrNotFound):
		return domain.Role{}, fmt.Errorf("orgmgmt: update role: own membership: %w", err)
	}

	// Same-id rename to the current name passes through.
	if name != role.Name {
		if err := s.requireNameFree(ctx, orgID, name); err != nil {
			return domain.Role{}, err
		}
	}

	now := s.clock.Now().UTC()
	role.Name = name
	role.Description = description
	role.Permissions = defaultStringSlice(perms)
	role.UpdatedAt = now

	// Snapshot the affected members and the role set before the write. The
	// post-update set is built in memory so a member whose access shrinks can
	// have API tokens revoked before the role changes; a retry after a failed
	// write would no longer see the old grants.
	members, err := s.repo.ListMembersWithRole(ctx, orgID, roleID)
	if err != nil {
		return domain.Role{}, fmt.Errorf("orgmgmt: update role: list members: %w", err)
	}
	rolesBefore, err := s.repo.GetRolesByOrgID(ctx, orgID)
	if err != nil {
		return domain.Role{}, fmt.Errorf("orgmgmt: update role: roles: %w", err)
	}
	rolesAfter := make([]domain.Role, len(rolesBefore))
	copy(rolesAfter, rolesBefore)
	for i := range rolesAfter {
		if rolesAfter[i].ID == roleID {
			rolesAfter[i] = role
		}
	}
	for _, m := range members {
		if m.UserID == nil {
			continue
		}
		after := rbac.ResolvePermissions(m, rolesAfter)
		if !droppedPermissions(rbac.ResolvePermissions(m, rolesBefore), after) {
			continue
		}
		if err := s.revokeExceedingTokens(ctx, orgID, *m.UserID, after); err != nil {
			return domain.Role{}, fmt.Errorf("orgmgmt: update role: revoke api tokens: %w", err)
		}
		if err := s.withdrawExceedingInvites(ctx, orgID, *m.UserID, after, rolesAfter); err != nil {
			return domain.Role{}, fmt.Errorf("orgmgmt: update role: %w", err)
		}
	}

	// The role and the sessions of every member holding it change together:
	// a refresh failing after the commit would leave those sessions with the
	// old permissions.
	var updated domain.Role
	if err := s.repo.RunInTx(ctx, func(tx Repo) error {
		var err error
		if updated, err = tx.UpdateRole(ctx, role); err != nil {
			return err
		}
		for _, m := range members {
			if m.UserID == nil || !slices.Contains(m.Roles, roleID) {
				continue
			}
			if err := tx.RefreshSessionPermissionsForOrg(ctx, *m.UserID, orgID, rbac.ResolvePermissions(m, rolesAfter)); err != nil {
				return fmt.Errorf("refresh sessions: %w", err)
			}
		}
		return nil
	}); err != nil {
		return domain.Role{}, fmt.Errorf("orgmgmt: update role: %w", err)
	}
	s.recordRole(ctx, orgID, "role.update", updated)
	return updated, nil
}

// DeleteRole removes a role. Returns ErrRoleStillAssigned if any member in
// the org currently holds it (force the caller to reassign first).
func (s *Service) DeleteRole(ctx context.Context, sess core.Session, orgID, roleID string) error {
	role, err := s.GetRole(ctx, orgID, roleID)
	if err != nil {
		return err
	}
	// Same rule as UpdateRole: only someone holding every permission in the
	// role may remove it.
	if err := requireHeld(sess, role.Permissions); err != nil {
		return err
	}
	count, err := s.repo.CountMembersWithRole(ctx, orgID, role.ID)
	if err != nil {
		return fmt.Errorf("orgmgmt: delete role: count: %w", err)
	}
	if count > 0 {
		return ErrRoleStillAssigned
	}
	if err := s.repo.DeleteRole(ctx, roleID); err != nil {
		return fmt.Errorf("orgmgmt: delete role: %w", err)
	}
	s.recordRole(ctx, orgID, "role.delete", role)
	return nil
}
