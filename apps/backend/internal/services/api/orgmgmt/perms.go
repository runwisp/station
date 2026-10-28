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

// deleteKeepingOwner deletes a membership unless that leaves the org
// without an owner.
func (s *Service) deleteKeepingOwner(ctx context.Context, orgID, memberID string) error {
	return s.repo.RunInTx(ctx, func(tx Repo) error {
		if err := tx.DeleteMember(ctx, memberID); err != nil {
			return err
		}
		return keepsOwner(ctx, tx, orgID)
	})
}

// ownerRoleIDs returns the roles granting `*`. Effective permissions (direct
// unioned with roles) make an owner: members promoted through the Owner role
// hold `*` only via the role, with an empty direct-permissions column, and a
// direct-column-only count would let the org be locked out of all
// administration.
func ownerRoleIDs(roles []domain.Role) []string {
	ids := []string{}
	for _, r := range roles {
		if slices.Contains(r.Permissions, "*") {
			ids = append(ids, r.ID)
		}
	}
	return ids
}

// isOwner reports whether m is an active member whose effective permissions
// include `*`.
func isOwner(m domain.Member, roles []domain.Role) bool {
	return m.Status == domain.MemberActive && slices.Contains(rbac.ResolvePermissions(m, roles), "*")
}

// getMemberRow returns the bare membership row without user-info decoration.
// Internal callers that don't render user fields (UpdateMember, RemoveMember)
// use this to avoid the extra platform-DB round-trip.
func (s *Service) getMemberRow(ctx context.Context, orgID, memberID string) (domain.Member, error) {
	member, err := s.repo.GetMemberByID(ctx, memberID)
	if err != nil {
		if errors.Is(err, core.ErrNotFound) {
			return domain.Member{}, ErrMemberNotFound
		}
		return domain.Member{}, fmt.Errorf("orgmgmt: get member: %w", err)
	}
	if member.OrgID != orgID {
		return domain.Member{}, ErrMemberNotFound
	}
	return member, nil
}

// attachUser resolves a single member's linked user record. Pending invites
// without a userId return user==nil, not an error.
func (s *Service) attachUser(ctx context.Context, m domain.Member) (MemberWithUser, error) {
	out := MemberWithUser{Member: m}
	if m.UserID == nil || *m.UserID == "" {
		return out, nil
	}
	u, err := s.repo.GetUserByID(ctx, *m.UserID)
	if err != nil {
		if errors.Is(err, core.ErrNotFound) {
			return out, nil
		}
		return MemberWithUser{}, fmt.Errorf("orgmgmt: attach user: %w", err)
	}
	out.User = &u
	return out, nil
}
