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

