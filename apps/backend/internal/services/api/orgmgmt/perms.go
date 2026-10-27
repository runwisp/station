package orgmgmt

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/rbac"
)

// validatePermissions returns ErrInvalidPermission for the first entry in
// perms that doesn't match the SystemPermissions catalog.
func validatePermissions(perms []string) error {
	for _, p := range perms {
		if !rbac.ValidatePermission(p) {
			return fmt.Errorf("%w: %s", ErrInvalidPermission, p)
		}
	}
	return nil
}

// requireHeld returns ErrPermissionNotHeld for the first entry in perms the
// caller doesn't hold. Every grant, revoke or removal is checked against both
// the old and the new permission set, so nobody can hand out, strip or remove
// access above their own.
func requireHeld(sess core.Session, perms []string) error {
	for _, p := range perms {
		if !rbac.HasPermission(sess.Permissions, p) {
			return fmt.Errorf("%w: %s", ErrPermissionNotHeld, p)
		}
	}
	return nil
}

// droppedPermissions reports whether next no longer covers every permission
// in prev.
func droppedPermissions(prev, next []string) bool {
	for _, p := range prev {
		if !rbac.HasPermission(next, p) {
			return true
		}
	}
	return false
}

// revokeExceedingTokens deletes userID's API tokens in orgID that hold a
// permission perms no longer covers. Tokens bake their creator's permissions
// at mint time, so a membership or role reduction must revoke them explicitly
// or the old grants outlive the demotion; tokens still within perms keep
// working.
func (s *Service) revokeExceedingTokens(ctx context.Context, orgID, userID string, perms []string) error {
	tokens, err := s.repo.ListAPITokensByCreator(ctx, orgID, userID)
	if err != nil {
		return err
	}
	for _, t := range tokens {
		if !droppedPermissions(t.Permissions, perms) {
			continue
		}
		if err := s.repo.DeleteAPIToken(ctx, orgID, t.ID); err != nil && !errors.Is(err, core.ErrNotFound) {
			return err
		}
	}
	return nil
}

// recomputeMemberPerms loads the org's roles and unions them with the
// member's direct permissions. Used after any role/membership mutation that
// changes the effective permission set for a single member.
func (s *Service) recomputeMemberPerms(ctx context.Context, repo Repo, orgID string, member domain.Member) ([]string, error) {
	roles, err := repo.GetRolesByOrgID(ctx, orgID)
	if err != nil {
		return nil, fmt.Errorf("orgmgmt: recompute perms: roles: %w", err)
	}
	return rbac.ResolvePermissions(member, roles), nil
}

// isUser reports whether m is linked to userID (never true for "").
func isUser(m domain.Member, userID string) bool {
	return userID != "" && m.UserID != nil && *m.UserID == userID
}

// guardTarget runs the checks shared by every change to an existing
// membership: never yourself, and never someone holding access the caller
// lacks. Returns the org's roles for the caller's own permission math.
func (s *Service) guardTarget(ctx context.Context, sess core.Session, orgID string, target domain.Member) ([]domain.Role, error) {
	if isUser(target, sess.UserID) {
		return nil, ErrSelfEdit
	}
	roles, err := s.repo.GetRolesByOrgID(ctx, orgID)
	if err != nil {
		return nil, fmt.Errorf("orgmgmt: roles: %w", err)
	}
	if err := requireHeld(sess, rbac.ResolvePermissions(target, roles)); err != nil {
		return nil, err
	}
	return roles, nil
}

// isLastOwner reports whether at most one active member of the org holds
// `*`. Every org keeps at least one owner, so that one can't leave, be
// removed or be demoted.
func (s *Service) isLastOwner(ctx context.Context, orgID string, roles []domain.Role) (bool, error) {
	n, err := s.repo.CountOwners(ctx, orgID, ownerRoleIDs(roles), 2)
	if err != nil {
		return false, fmt.Errorf("orgmgmt: count owners: %w", err)
	}
	return n <= 1, nil
}

// keepsOwner fails with ErrLastOwner when the org, as r sees it, has no
// owner left. It runs inside the transaction that removed or
// demoted one: isLastOwner reads before the write, so two owners demoting
// each other at once would both pass it, and SERIALIZABLE makes one of them
// see the other's write here.
func keepsOwner(ctx context.Context, r Repo, orgID string) error {
	roles, err := r.GetRolesByOrgID(ctx, orgID)
	if err != nil {
		return fmt.Errorf("orgmgmt: count owners: roles: %w", err)
	}
	n, err := r.CountOwners(ctx, orgID, ownerRoleIDs(roles), 1)
	if err != nil {
		return fmt.Errorf("orgmgmt: count owners: %w", err)
	}
	if n == 0 {
		return ErrLastOwner
	}
	return nil
}

