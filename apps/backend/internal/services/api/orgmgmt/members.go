package orgmgmt

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/runwisp/station-backend/internal/auth/magiclink"
	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/platform/pagecursor"
	"github.com/runwisp/station-backend/internal/platform/ptr"
	"github.com/runwisp/station-backend/internal/rbac"
	"github.com/runwisp/station-backend/internal/util"
)

// MemberWithUser bundles a membership row with the joined user when the
// invite has been accepted. User is nil for pending invites where
// member.UserID is unset. LastOwner marks the org's only owner, who can't
// leave, be removed or be demoted.
type MemberWithUser struct {
	Member    domain.Member
	User      *domain.User
	LastOwner bool
}

// ListMembers reads one page of an org's membership rows (active + invited),
// with the user record where one is linked; total is set on the first page
// only.
func (s *Service) ListMembers(ctx context.Context, orgID string, f domain.MemberListFilter) (out []MemberWithUser, more bool, total *int, err error) {
	items, more, total, err := pagecursor.Read(f.Limit, f.After == "",
		func(limit int) ([]domain.MemberListItem, error) {
			f := f
			f.Limit = limit
			return s.repo.ListMemberPage(ctx, orgID, f)
		},
		func(limit int) (int, error) { return s.repo.CountMembers(ctx, orgID, f, limit) })
	if err != nil {
		return nil, false, nil, fmt.Errorf("orgmgmt: list members: %w", err)
	}
	roles, err := s.repo.GetRolesByOrgID(ctx, orgID)
	if err != nil {
		return nil, false, nil, fmt.Errorf("orgmgmt: list members: roles: %w", err)
	}
	out = make([]MemberWithUser, len(items))
	anyOwner := false
	for i, it := range items {
		out[i] = MemberWithUser{Member: it.Member, User: it.User}
		anyOwner = anyOwner || isOwner(it.Member, roles)
	}
	// Only a page holding an owner needs to know whether it is the last one.
	if anyOwner {
		last, err := s.isLastOwner(ctx, orgID, roles)
		if err != nil {
			return nil, false, nil, err
		}
		for i := range out {
			out[i].LastOwner = last && isOwner(out[i].Member, roles)
		}
	}
	return out, more, total, nil
}

// MyMember returns the caller's own membership in the org.
func (s *Service) MyMember(ctx context.Context, orgID, userID string) (MemberWithUser, error) {
	m, err := s.repo.GetMemberByOrgUser(ctx, orgID, userID)
	if err != nil {
		return MemberWithUser{}, notFoundAs(err, ErrMemberNotFound, "my member")
	}
	return s.GetMember(ctx, orgID, m.ID)
}

// GetMember returns a single membership row decorated with the user record.
func (s *Service) GetMember(ctx context.Context, orgID, memberID string) (MemberWithUser, error) {
	member, err := s.getMemberRow(ctx, orgID, memberID)
	if err != nil {
		return MemberWithUser{}, err
	}
	out, err := s.attachUser(ctx, member)
	if err != nil {
		return MemberWithUser{}, err
	}
	roles, err := s.repo.GetRolesByOrgID(ctx, orgID)
	if err != nil {
		return MemberWithUser{}, fmt.Errorf("orgmgmt: get member: roles: %w", err)
	}
	if isOwner(member, roles) {
		if out.LastOwner, err = s.isLastOwner(ctx, orgID, roles); err != nil {
			return MemberWithUser{}, err
		}
	}
	return out, nil
}

// maxInvites per org and maxUserInvites per inviting user, per
// inviteWindow: every invite mails an address the org admin picks, naming an
// org they named, through the operator's relay, so an org can't turn invites
// into a phishing or spam cannon. The per-user cap stops one account from
// multiplying the per-org one by creating orgs.
const (
	maxInvites     = 100
	maxUserInvites = 200
	inviteWindow   = time.Hour
)

// InviteMember mints a magic-link invite for email and inserts a pending
// membership row scoped to orgID. Reinviting an already-invited address is
// idempotent: the existing row's roles + permissions are rewritten and a
// fresh token is sent. name is optional; a blank name keeps any earlier one.
// loc is the inviter's time zone, used to print the expiry in the email.
// Returns the accept link when no email could be sent (SMTP unconfigured) so
// the inviter can deliver it; empty when emailed.
// The invite can't grant more than the caller holds.
func (s *Service) InviteMember(ctx context.Context, sess core.Session, orgID, email, name string, loc *time.Location, roleIDs, perms []string) (string, error) {
	email = util.NormalizeEmail(email)
	name = strings.TrimSpace(name)
	if email == "" {
		return "", fmt.Errorf("orgmgmt: invite member: email is empty")
	}

	if err := validatePermissions(perms); err != nil {
		return "", err
	}
	if len(perms) > 0 && !s.has(core.GrantMemberPermissions) {
		return "", ErrUnlicensed
	}
	roles, err := s.repo.GetRolesByOrgID(ctx, orgID)
	if err != nil {
		return "", fmt.Errorf("orgmgmt: invite member: roles: %w", err)
	}
	if err := requireHeld(sess, rbac.ResolvePermissions(domain.Member{Roles: roleIDs, Permissions: perms}, roles)); err != nil {
		return "", err
	}
	if s.attempts != nil {
		if ok, _, err := s.attempts.Allow(ctx, orgID, "invite", maxInvites, inviteWindow); err == nil && !ok {
			return "", ErrInviteLimited
		}
		if ok, _, err := s.attempts.Allow(ctx, sess.UserID, "invite-user", maxUserInvites, inviteWindow); err == nil && !ok {
			return "", ErrInviteLimited
		}
	}

	org, err := s.repo.GetOrganizationByID(ctx, orgID)
	if err != nil {
		return "", notFoundAs(err, ErrOrgNotFound, "invite member: org")
	}

	now := s.clock.Now().UTC()

	// Reject if a user with that email is already an active member.
	if existing, err := s.repo.GetUserByEmail(ctx, email); err == nil && existing.ID != "" {
		if m, err := s.repo.GetMemberByOrgUser(ctx, orgID, existing.ID); err == nil && m.Status == domain.MemberActive {
			return "", ErrAlreadyMember
		}
	}

	// Upsert the invited member row.
	emailCopy := email
	row := domain.Member{
		OrgID:        orgID,
		InvitedEmail: &emailCopy,
		Roles:        ptr.OrEmpty(roleIDs),
		Permissions:  ptr.OrEmpty(perms),
		Status:       domain.MemberInvited,
		UpdatedAt:    now,
	}

	existing, err := s.repo.GetMemberByOrgEmail(ctx, orgID, email)
	if name != "" {
		row.InvitedName = &name
	}
	switch {
	case err == nil:
		// Rewriting a pending invite is a change to it: the caller must
		// outrank what it already grants, too.
		if err := requireHeld(sess, rbac.ResolvePermissions(existing, roles)); err != nil {
			return "", err
		}
		row.ID = existing.ID
		row.UserID = existing.UserID
		if name == "" {
			row.InvitedName = existing.InvitedName
		}
		if _, err := s.repo.UpdateMember(ctx, row); err != nil {
			return "", fmt.Errorf("orgmgmt: invite member: update existing: %w", err)
		}
		s.recordMember(ctx, "member.invite", row, grantDetails(roles, roleIDs, perms))
	case errors.Is(err, core.ErrNotFound):
		if n, err := s.repo.CountMembers(ctx, orgID, domain.MemberListFilter{}, maxOrgMembers); err != nil {
			return "", fmt.Errorf("orgmgmt: invite member: count: %w", err)
		} else if n >= maxOrgMembers {
			return "", ErrMemberLimit
		}
		row.ID = util.NewULID()
		if sess.UserID != "" {
			row.InvitedBy = &sess.UserID
		}
		if _, err := s.repo.InsertMember(ctx, row); err != nil {
			return "", fmt.Errorf("orgmgmt: invite member: insert: %w", err)
		}
		s.recordMember(ctx, "member.invite", row, grantDetails(roles, roleIDs, perms))
	default:
		return "", fmt.Errorf("orgmgmt: invite member: lookup: %w", err)
	}

	dashURL := s.dash.Get()
	token, err := s.sender.SendOrgInvite(ctx, orgID, org.Name, email, dashURL, loc)
	switch {
	case err == nil:
		return "", nil
	case errors.Is(err, magiclink.ErrEmailDisabled):
		// No SMTP: the invite is valid, the inviter delivers the link themselves.
		return magiclink.InviteLink(dashURL, token), nil
	default:
		return "", fmt.Errorf("orgmgmt: invite member: send: %w", err)
	}
}

// UpdateMember changes the roles + permissions on a membership row and
// refreshes any sessions the member has scoped to this org. Refuses
// self-edits, a target or a new grant above the caller's own access, and
// demoting the last owner. A reduction also revokes the member's
// API tokens in this org that exceed the new grants (they are baked in at
// mint time) and withdraws their pending invites that do.
func (s *Service) UpdateMember(ctx context.Context, sess core.Session, orgID, memberID string, roleIDs, perms []string) (MemberWithUser, error) {
	if err := validatePermissions(perms); err != nil {
		return MemberWithUser{}, err
	}

	target, err := s.getMemberRow(ctx, orgID, memberID)
	if err != nil {
		return MemberWithUser{}, err
	}
	roles, err := s.guardTarget(ctx, sess, orgID, target)
	if err != nil {
		return MemberWithUser{}, err
	}

	// Without a license a member keeps the permissions of their own they
	// have, or loses some, but gets no new ones.
	if !s.has(core.GrantMemberPermissions) && slices.ContainsFunc(perms, func(p string) bool { return !slices.Contains(target.Permissions, p) }) {
		return MemberWithUser{}, ErrUnlicensed
	}

	next := target
	next.Roles = ptr.OrEmpty(roleIDs)
	next.Permissions = ptr.OrEmpty(perms)
	next.UpdatedAt = s.clock.Now().UTC()
	newPerms := rbac.ResolvePermissions(next, roles)
	if err := requireHeld(sess, newPerms); err != nil {
		return MemberWithUser{}, err
	}
	if isOwner(target, roles) && !isOwner(next, roles) {
		if last, err := s.isLastOwner(ctx, orgID, roles); err != nil {
			return MemberWithUser{}, err
		} else if last {
			return MemberWithUser{}, ErrLastOwner
		}
	}

	// Revoke before the write: if the update fails the tokens are gone (safe),
	// while revoking after would be skipped by a retry that no longer sees the
	// old grants.
	if target.UserID != nil && droppedPermissions(rbac.ResolvePermissions(target, roles), newPerms) {
		if err := s.revokeExceedingTokens(ctx, orgID, *target.UserID, newPerms); err != nil {
			return MemberWithUser{}, fmt.Errorf("orgmgmt: update member: revoke api tokens: %w", err)
		}
		if err := s.withdrawExceedingInvites(ctx, orgID, *target.UserID, newPerms, roles); err != nil {
			return MemberWithUser{}, fmt.Errorf("orgmgmt: update member: %w", err)
		}
	}

	var updated domain.Member
	if err := s.repo.RunInTx(ctx, func(tx Repo) error {
		var err error
		if updated, err = tx.UpdateMember(ctx, next); err != nil {
			return err
		}
		if err := keepsOwner(ctx, tx, orgID); err != nil {
			return err
		}
		if updated.UserID == nil {
			return nil
		}
		return tx.RefreshSessionPermissionsForOrg(ctx, *updated.UserID, orgID, newPerms)
	}); errors.Is(err, ErrLastOwner) {
		return MemberWithUser{}, err
	} else if err != nil {
		return MemberWithUser{}, fmt.Errorf("orgmgmt: update member: %w", err)
	}

	s.recordMember(ctx, "member.update", updated, grantDetails(roles, updated.Roles, updated.Permissions))
	return s.attachUser(ctx, updated)
}

// RemoveMember deletes a membership row. Refuses self-removal, a target
// holding access the caller lacks, and the last owner.
func (s *Service) RemoveMember(ctx context.Context, sess core.Session, orgID, memberID string) error {
	target, err := s.getMemberRow(ctx, orgID, memberID)
	if err != nil {
		return err
	}
	roles, err := s.guardTarget(ctx, sess, orgID, target)
	if err != nil {
		return err
	}
	if isOwner(target, roles) {
		if last, err := s.isLastOwner(ctx, orgID, roles); err != nil {
			return err
		} else if last {
			return ErrLastOwner
		}
	}

	// One transaction: a removal that fails half-way must not leave the
	// member gone but their API tokens or session permissions alive, and a
	// concurrent removal of the other owner must not leave the org ownerless.
	if err := s.repo.RunInTx(ctx, func(tx Repo) error {
		if err := tx.DeleteMember(ctx, memberID); err != nil {
			return err
		}
		if err := keepsOwner(ctx, tx, orgID); err != nil {
			return err
		}
		if target.UserID == nil {
			return nil
		}
		// A removed member's API tokens must die with their membership.
		if err := tx.DeleteAPITokensByCreator(ctx, orgID, *target.UserID); err != nil {
			return fmt.Errorf("revoke api tokens: %w", err)
		}
		return tx.ClearSessionPermissionsForOrg(ctx, *target.UserID, orgID)
	}); errors.Is(err, ErrLastOwner) {
		return err
	} else if err != nil {
		return fmt.Errorf("orgmgmt: remove member: %w", err)
	}
	if target.Status == domain.MemberInvited && target.InvitedEmail != nil {
		if err := s.sender.RevokeOrgInvite(ctx, orgID, *target.InvitedEmail); err != nil {
			return fmt.Errorf("orgmgmt: remove member: %w", err)
		}
	}
	if target.UserID != nil {
		if err := s.withdrawInvitesBy(ctx, orgID, *target.UserID); err != nil {
			return fmt.Errorf("orgmgmt: remove member: %w", err)
		}
	}
	s.recordMember(ctx, "member.remove", target, nil)
	return nil
}

// withdrawInvitesBy deletes the org's pending invites userID sent and
// revokes their links: a member on the way out could otherwise invite an
// address of their own and accept it after being removed.
func (s *Service) withdrawInvitesBy(ctx context.Context, orgID, userID string) error {
	return s.withdrawInvitesWhere(ctx, orgID, userID, func(domain.Member) bool { return true })
}

// withdrawExceedingInvites withdraws userID's pending invites that grant more
// than perms (resolved with roles): a member about to be demoted could
// otherwise invite an address of their own and get the old access back by
// accepting it afterwards. Invites still within perms stay.
func (s *Service) withdrawExceedingInvites(ctx context.Context, orgID, userID string, perms []string, roles []domain.Role) error {
	return s.withdrawInvitesWhere(ctx, orgID, userID, func(m domain.Member) bool {
		return droppedPermissions(rbac.ResolvePermissions(m, roles), perms)
	})
}

func (s *Service) withdrawInvitesWhere(ctx context.Context, orgID, userID string, withdraw func(domain.Member) bool) error {
	invites, err := s.repo.ListInvitesSentBy(ctx, orgID, userID)
	if err != nil {
		return fmt.Errorf("withdraw invites: %w", err)
	}
	for _, m := range invites {
		if !withdraw(m) {
			continue
		}
		if err := s.repo.DeleteMember(ctx, m.ID); err != nil {
			return fmt.Errorf("withdraw invite: %w", err)
		}
		if m.InvitedEmail != nil {
			if err := s.sender.RevokeOrgInvite(ctx, orgID, *m.InvitedEmail); err != nil {
				return fmt.Errorf("withdraw invite: %w", err)
			}
		}
		s.recordMember(ctx, "member.remove", m, nil)
	}
	return nil
}

// AcceptInvite consumes a single-use invite token and activates the
// caller's membership in the invite's org. The session's active org is
// switched to the new membership and permissions are refreshed.
func (s *Service) AcceptInvite(ctx context.Context, sess core.Session, fullToken string) (domain.Organization, error) {
	now := s.clock.Now().UTC()
	row, member, email, err := s.resolveInvite(ctx, fullToken, now)
	if err != nil {
		return domain.Organization{}, err
	}
	user, err := s.repo.GetUserByID(ctx, sess.UserID)
	if err != nil {
		return domain.Organization{}, fmt.Errorf("orgmgmt: accept invite: user: %w", err)
	}
	if util.NormalizeEmail(user.Email) != email {
		return domain.Organization{}, ErrInviteEmailMismatch
	}
	return s.activateInvite(ctx, sess, member, row.ID, now)
}

// activateInvite turns the pending membership into the caller's active one,
// consumes its invite token, and switches the session to the org. A caller who
// is a member already (invited at an address they moved to since) keeps the
// membership they have, and the invite is dropped.
func (s *Service) activateInvite(ctx context.Context, sess core.Session, member domain.Member, verificationID string, now time.Time) (domain.Organization, error) {
	orgID := member.OrgID
	uid := sess.UserID
	updated, err := s.repo.GetMemberByOrgUser(ctx, orgID, uid)
	joined := errors.Is(err, core.ErrNotFound)
	switch {
	case joined:
		member.UserID = &uid
		member.InvitedEmail = nil
		member.InvitedName = nil
		member.Status = domain.MemberActive
		member.UpdatedAt = now
		updated, err = s.repo.UpdateMember(ctx, member)
	case err == nil:
		err = s.repo.DeleteMember(ctx, member.ID)
	}
	if err != nil {
		return domain.Organization{}, fmt.Errorf("orgmgmt: accept invite: activate: %w", err)
	}
	if err := s.repo.DeleteVerification(ctx, verificationID); err != nil {
		return domain.Organization{}, fmt.Errorf("orgmgmt: accept invite: delete token: %w", err)
	}

	perms, err := s.recomputeMemberPerms(ctx, s.repo, orgID, updated)
	if err != nil {
		return domain.Organization{}, err
	}
	if err := s.sessions.UpdateActiveOrg(ctx, sess.ID, orgID, perms); err != nil {
		return domain.Organization{}, fmt.Errorf("orgmgmt: accept invite: session: %w", err)
	}

	org, err := s.repo.GetOrganizationByID(ctx, orgID)
	if err != nil {
		return domain.Organization{}, fmt.Errorf("orgmgmt: accept invite: org: %w", err)
	}
	if joined {
		s.recordMember(ctx, "member.join", updated, nil)
	}
	return org, nil
}
