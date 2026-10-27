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
)

// InviteInfo describes a pending invite to whoever holds its token, so the
// dashboard can explain it before anyone signs in.
type InviteInfo struct {
	OrgID      string
	OrgName    string
	Email      string
	Name       string // the name the inviter gave, "" when none
	InvitedBy  string // the inviter's display name, "" when unknown
	RoleName   string // the granted roles' names, comma-separated; "" when none
	ExpiresAt  time.Time
	HasAccount bool // an account with Email exists: sign in rather than sign up
}

// LookupInvite reports what fullToken invites to without consuming it.
// Possession of the token is the authorization, as for AcceptInvite.
func (s *Service) LookupInvite(ctx context.Context, fullToken string) (InviteInfo, error) {
	row, member, email, err := s.resolveInvite(ctx, fullToken, s.clock.Now().UTC())
	if err != nil {
		return InviteInfo{}, err
	}
	org, err := s.repo.GetOrganizationByID(ctx, member.OrgID)
	if err != nil {
		return InviteInfo{}, fmt.Errorf("orgmgmt: lookup invite: org: %w", err)
	}
	_, err = s.repo.GetUserByEmail(ctx, email)
	if err != nil && !errors.Is(err, core.ErrNotFound) {
		return InviteInfo{}, fmt.Errorf("orgmgmt: lookup invite: user: %w", err)
	}
	info := InviteInfo{
		OrgID:      org.ID,
		OrgName:    org.Name,
		Email:      email,
		Name:       invitedName(member),
		ExpiresAt:  row.ExpiresAt,
		HasAccount: err == nil,
	}
	// Best effort: the page reads fine without either.
	if member.InvitedBy != nil {
		if u, err := s.repo.GetUserByID(ctx, *member.InvitedBy); err == nil {
			info.InvitedBy = u.Name
		}
	}
	if roles, err := s.repo.GetRolesByOrgID(ctx, member.OrgID); err == nil {
		var names []string
		for _, r := range roles {
			if slices.Contains(member.Roles, r.ID) {
				names = append(names, r.Name)
			}
		}
		info.RoleName = strings.Join(names, ", ")
	}
	return info, nil
}

// InviteLink replaces a pending invite's token and returns the new accept
// link, for an inviter to deliver by hand (the store keeps only token hashes,
// so the old link can't be shown again). Links handed out earlier stop
// working. Like any change to a membership, the caller must hold what the
// invite grants.
func (s *Service) InviteLink(ctx context.Context, sess core.Session, orgID, memberID string) (string, error) {
	target, err := s.getMemberRow(ctx, orgID, memberID)
	if err != nil {
		return "", err
	}
	if target.Status != domain.MemberInvited || target.InvitedEmail == nil {
		return "", ErrNotInvited
	}
	if _, err := s.guardTarget(ctx, sess, orgID, target); err != nil {
		return "", err
	}
	token, err := s.sender.ReissueOrgInvite(ctx, orgID, *target.InvitedEmail)
	if err != nil {
		return "", fmt.Errorf("orgmgmt: invite link: %w", err)
	}
	s.recordMember(ctx, "member.invite_link", target, nil)
	return magiclink.InviteLink(s.dash.Get(), token), nil
}

// resolveInvite validates fullToken and returns its verifications row, the
// pending membership it activates, and the invited email. Any token that is
// malformed, expired, forged, or whose membership was since removed is
// ErrInvalidInviteToken.
func (s *Service) resolveInvite(ctx context.Context, fullToken string, now time.Time) (domain.Verification, domain.Member, string, error) {
	fail := func(err error) (domain.Verification, domain.Member, string, error) {
		return domain.Verification{}, domain.Member{}, "", err
	}
	if fullToken == "" {
		return fail(ErrInvalidInviteToken)
	}
	row, err := s.repo.GetVerificationByValueHash(ctx, magiclink.TokenHash(fullToken), now)
	if err != nil {
		if errors.Is(err, core.ErrNotFound) {
			return fail(ErrInvalidInviteToken)
		}
		return fail(fmt.Errorf("orgmgmt: resolve invite: lookup: %w", err))
	}
	orgID, email, ok := parseInviteIdentifier(row.Identifier)
	if !ok {
		return fail(ErrInvalidInviteToken)
	}
	if err := s.sender.VerifyTokenForIdentifier(row.Identifier, fullToken, row.ExpiresAt, now); err != nil {
		return fail(ErrInvalidInviteToken)
	}
	member, err := s.repo.GetMemberByOrgEmail(ctx, orgID, email)
	if err != nil {
		if errors.Is(err, core.ErrNotFound) {
			return fail(ErrInvalidInviteToken)
		}
		return fail(fmt.Errorf("orgmgmt: resolve invite: member lookup: %w", err))
	}
	return row, member, email, nil
}

func parseInviteIdentifier(s string) (orgID, email string, ok bool) {
	const prefix = "invite:"
	if !strings.HasPrefix(s, prefix) {
		return "", "", false
	}
	rest := s[len(prefix):]
	colon := strings.IndexByte(rest, ':')
	if colon <= 0 || colon == len(rest)-1 {
		return "", "", false
	}
	return rest[:colon], rest[colon+1:], true
}

// invitedName is the name the inviter gave the invitee, "" when none.
func invitedName(m domain.Member) string {
	if m.InvitedName == nil {
		return ""
	}
	return *m.InvitedName
}
