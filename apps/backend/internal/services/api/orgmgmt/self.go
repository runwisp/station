package orgmgmt

import (
	"context"
	"errors"
	"fmt"

	"github.com/runwisp/station-backend/internal/auth/magiclink"
	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/platform/pagecursor"
	"github.com/runwisp/station-backend/internal/util"
)

// MyInvite is a pending invite addressed to the caller's email.
type MyInvite = domain.MyInvite

// ListMyInvites reads one page of the live invites addressed to the caller's
// email, in id order, so a signed-in user can join without the emailed
// link: after is the last id of the previous page ("" for the first). Only
// a proven address counts (see callerEmail); otherwise there are none.
// total is set on the first page only.
func (s *Service) ListMyInvites(ctx context.Context, sess core.Session, after string, limit int) (invites []MyInvite, more bool, total *int, err error) {
	email, err := s.callerEmail(ctx, sess)
	if err != nil {
		return nil, false, nil, err
	}
	if email == "" {
		zero := 0
		return []MyInvite{}, false, &zero, nil
	}
	now := s.clock.Now().UTC()
	invites, more, total, err = pagecursor.Read(limit, after == "",
		func(limit int) ([]MyInvite, error) { return s.repo.ListMyInvitePage(ctx, email, now, after, limit) },
		func(limit int) (int, error) { return s.repo.CountMyInvites(ctx, email, now, limit) })
	if err != nil {
		return nil, false, nil, fmt.Errorf("orgmgmt: my invites: %w", err)
	}
	return invites, more, total, nil
}

// AcceptMyInvite activates a live invite addressed to the caller.
func (s *Service) AcceptMyInvite(ctx context.Context, sess core.Session, memberID string) (domain.Organization, error) {
	member, email, err := s.myInvite(ctx, sess, memberID)
	if err != nil {
		return domain.Organization{}, err
	}
	now := s.clock.Now().UTC()
	v, err := s.repo.GetLiveVerificationByIdentifier(ctx, magiclink.OrgInviteIdentifier(member.OrgID, email), now)
	if errors.Is(err, core.ErrNotFound) {
		return domain.Organization{}, ErrInvalidInviteToken
	} else if err != nil {
		return domain.Organization{}, fmt.Errorf("orgmgmt: accept invite: token: %w", err)
	}
	return s.activateInvite(ctx, sess, member, v.ID, now)
}

// DeclineMyInvite drops a pending invite addressed to the caller, and its
// links with it.
func (s *Service) DeclineMyInvite(ctx context.Context, sess core.Session, memberID string) error {
	m, email, err := s.myInvite(ctx, sess, memberID)
	if err != nil {
		return err
	}
	if err := s.repo.DeleteMember(ctx, memberID); err != nil {
		return fmt.Errorf("orgmgmt: decline invite: %w", err)
	}
	if err := s.sender.RevokeOrgInvite(ctx, m.OrgID, email); err != nil {
		return fmt.Errorf("orgmgmt: decline invite: %w", err)
	}
	s.recordMember(ctx, "member.decline", m, nil)
	return nil
}

// myInvite loads a pending membership and checks it is addressed to the
// caller. Anything else is ErrInvalidInviteToken, so IDs can't be probed.
func (s *Service) myInvite(ctx context.Context, sess core.Session, memberID string) (domain.Member, string, error) {
	email, err := s.callerEmail(ctx, sess)
	if err != nil {
		return domain.Member{}, "", err
	}
	if email == "" {
		return domain.Member{}, "", ErrInvalidInviteToken
	}
	m, err := s.repo.GetMemberByID(ctx, memberID)
	if errors.Is(err, core.ErrNotFound) {
		return domain.Member{}, "", ErrInvalidInviteToken
	} else if err != nil {
		return domain.Member{}, "", fmt.Errorf("orgmgmt: invite: %w", err)
	}
	if m.Status != domain.MemberInvited || m.InvitedEmail == nil || *m.InvitedEmail != email {
		return domain.Member{}, "", ErrInvalidInviteToken
	}
	return m, email, nil
}

// callerEmail is the caller's address when it was proven (a verification
// link, an invite, single sign-on), "" otherwise: anyone can put an unproven
// address on their own account, and must not collect its invites with it.
func (s *Service) callerEmail(ctx context.Context, sess core.Session) (string, error) {
	user, err := s.repo.GetUserByID(ctx, sess.UserID)
	if err != nil {
		return "", fmt.Errorf("orgmgmt: user: %w", err)
	}
	if user.EmailVerifiedAt == nil {
		return "", nil
	}
	return util.NormalizeEmail(user.Email), nil
}

// LeaveOrg removes the caller's own membership. The last owner can't leave:
// the org would be left with nobody to run it.
func (s *Service) LeaveOrg(ctx context.Context, sess core.Session, orgID string) error {
	m, err := s.repo.GetMemberByOrgUser(ctx, orgID, sess.UserID)
	if errors.Is(err, core.ErrNotFound) {
		return ErrMemberNotFound
	} else if err != nil {
		return fmt.Errorf("orgmgmt: leave: %w", err)
	}
	roles, err := s.repo.GetRolesByOrgID(ctx, orgID)
	if err != nil {
		return fmt.Errorf("orgmgmt: leave: roles: %w", err)
	}
	if isOwner(m, roles) {
		if last, err := s.isLastOwner(ctx, orgID, roles); err != nil {
			return err
		} else if last {
			return ErrLastOwner
		}
	}
	if err := s.deleteKeepingOwner(ctx, orgID, m.ID); errors.Is(err, ErrLastOwner) {
		return err
	} else if err != nil {
		return fmt.Errorf("orgmgmt: leave: %w", err)
	}
	if err := s.repo.DeleteAPITokensByCreator(ctx, orgID, sess.UserID); err != nil {
		return fmt.Errorf("orgmgmt: leave: revoke api tokens: %w", err)
	}
	if err := s.repo.ClearSessionPermissionsForOrg(ctx, sess.UserID, orgID); err != nil {
		return fmt.Errorf("orgmgmt: leave: clear sessions: %w", err)
	}
	if err := s.withdrawInvitesBy(ctx, orgID, sess.UserID); err != nil {
		return fmt.Errorf("orgmgmt: leave: %w", err)
	}
	s.recordMember(ctx, "member.leave", m, nil)
	return nil
}
