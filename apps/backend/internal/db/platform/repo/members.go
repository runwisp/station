package platformrepo

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	platformsqlc "github.com/runwisp/station-backend/internal/db/platform/sqlc"
	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/platform/ptr"
)

// InsertMember writes a new membership row, JSON-encoding the roles +
// permissions slices to match the schema's TEXT-stored JSON columns.
func (r *Repo) InsertMember(ctx context.Context, m domain.Member) (domain.Member, error) {
	rolesJSON, err := encodeStringSliceJSON(m.Roles)
	if err != nil {
		return domain.Member{}, fmt.Errorf("encode roles: %w", err)
	}
	permsJSON, err := encodeStringSliceJSON(m.Permissions)
	if err != nil {
		return domain.Member{}, fmt.Errorf("encode permissions: %w", err)
	}
	row, err := r.q.InsertMember(ctx, platformsqlc.InsertMemberParams{
		ID:           m.ID,
		OrgID:        m.OrgID,
		UserID:       m.UserID,
		InvitedEmail: m.InvitedEmail,
		InvitedName:  m.InvitedName,
		Roles:        rolesJSON,
		Permissions:  permsJSON,
		Status:       string(m.Status),
		UpdatedAt:    timeToEpochMS(m.UpdatedAt),
		InvitedBy:    m.InvitedBy,
	})
	if err != nil {
		return domain.Member{}, mapNotFound(err)
	}
	return toDomainMember(row)
}

// ListMembersByUser returns every membership the user holds.
func (r *Repo) ListMembersByUser(ctx context.Context, userID string) ([]domain.Member, error) {
	rows, err := r.q.ListMembersByUser(ctx, &userID)
	if err != nil {
		return nil, err
	}
	return mapRows(rows, toDomainMember)
}

// ListMyInvitePage reads one page of the live invites addressed to email (in
// an active org), in id order after the id after ("" for the first page).
func (r *Repo) ListMyInvitePage(ctx context.Context, email string, now time.Time, after string, limit int) ([]domain.MyInvite, error) {
	rows, err := r.q.ListMyInvitePage(ctx, platformsqlc.ListMyInvitePageParams{Email: email, Now: timeToEpochMS(now), After: after, Limit: int64(limit)})
	if err != nil {
		return nil, err
	}
	out := make([]domain.MyInvite, len(rows))
	for i, row := range rows {
		out[i] = domain.MyInvite{ID: row.ID, OrgID: row.OrgID, OrgName: row.OrgName, ExpiresAt: epochMSToTime(row.ExpiresAt)}
	}
	return out, nil
}

// CountMyInvites counts the invites ListMyInvitePage pages through, up to
// limit.
func (r *Repo) CountMyInvites(ctx context.Context, email string, now time.Time, limit int) (int, error) {
	n, err := r.q.CountMyInvites(ctx, platformsqlc.CountMyInvitesParams{Email: email, Now: timeToEpochMS(now), Limit: int64(limit)})
	return int(n), err
}

// CountOwnedOrgs counts, up to limit, the orgs where userID is an owner.
func (r *Repo) CountOwnedOrgs(ctx context.Context, userID string, limit int) (int, error) {
	n, err := r.q.CountOwnedOrgs(ctx, platformsqlc.CountOwnedOrgsParams{UserID: userID, Limit: int64(limit)})
	return int(n), err
}

// CountOwners counts, up to limit, the org's active members holding `*`
// directly or through one of ownerRoles.
func (r *Repo) CountOwners(ctx context.Context, orgID string, ownerRoles []string, limit int) (int, error) {
	rolesJSON, err := encodeStringSliceJSON(ownerRoles)
	if err != nil {
		return 0, err
	}
	n, err := r.q.CountOwners(ctx, platformsqlc.CountOwnersParams{OrgID: orgID, OwnerRolesJson: rolesJSON, Limit: int64(limit)})
	return int(n), err
}

// CountActiveMembers counts the org's active members, up to limit.
func (r *Repo) CountActiveMembers(ctx context.Context, orgID string, limit int) (int, error) {
	n, err := r.q.CountActiveMembers(ctx, platformsqlc.CountActiveMembersParams{OrgID: orgID, Limit: int64(limit)})
	return int(n), err
}

// ListInvitesSentBy returns the org's pending invites userID sent.
func (r *Repo) ListInvitesSentBy(ctx context.Context, orgID, userID string) ([]domain.Member, error) {
	rows, err := r.q.ListInvitesSentBy(ctx, platformsqlc.ListInvitesSentByParams{OrgID: orgID, UserID: userID})
	if err != nil {
		return nil, err
	}
	return mapRows(rows, toDomainMember)
}

// ListMembersWithRole returns the org's members holding roleID, pending
// invites included.
func (r *Repo) ListMembersWithRole(ctx context.Context, orgID, roleID string) ([]domain.Member, error) {
	rows, err := r.q.ListMembersWithRole(ctx, platformsqlc.ListMembersWithRoleParams{OrgID: orgID, Role: roleID})
	if err != nil {
		return nil, err
	}
	return mapRows(rows, toDomainMember)
}

// RoleHolderCounts returns who holds each of roleIDs; roles nobody holds are
// absent.
func (r *Repo) RoleHolderCounts(ctx context.Context, orgID string, roleIDs []string) (map[string]domain.RoleHolders, error) {
	out := map[string]domain.RoleHolders{}
	if len(roleIDs) == 0 {
		return out, nil
	}
	idsJSON, err := encodeStringSliceJSON(roleIDs)
	if err != nil {
		return nil, err
	}
	rows, err := r.q.RoleHolderCounts(ctx, platformsqlc.RoleHolderCountsParams{OrgID: orgID, RoleIdsJson: idsJSON})
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		out[row.RoleID] = domain.RoleHolders{Members: int(row.Members), Invited: int(row.Invited)}
	}
	return out, nil
}

// ListMemberPage reads one page of the org's members with their users.
func (r *Repo) ListMemberPage(ctx context.Context, orgID string, f domain.MemberListFilter) ([]domain.MemberListItem, error) {
	rows, err := r.q.ListMemberPage(ctx, platformsqlc.ListMemberPageParams{
		OrgID: orgID, After: f.After, Q: strings.ToLower(f.Q), Role: f.Role, Limit: int64(f.Limit),
	})
	if err != nil {
		return nil, err
	}
	out := make([]domain.MemberListItem, len(rows))
	for i, row := range rows {
		m, err := toDomainMember(row.Member)
		if err != nil {
			return nil, err
		}
		out[i].Member = m
		if row.UserName != nil && row.UserEmail != nil && m.UserID != nil {
			out[i].User = &domain.User{ID: *m.UserID, Name: *row.UserName, Email: *row.UserEmail, Image: row.UserImage}
		}
	}
	return out, nil
}

// CountMembers counts the org's members f matches, ignoring its cursor, up
// to limit.
func (r *Repo) CountMembers(ctx context.Context, orgID string, f domain.MemberListFilter, limit int) (int, error) {
	n, err := r.q.CountMembers(ctx, platformsqlc.CountMembersParams{
		OrgID: orgID, Q: strings.ToLower(f.Q), Role: f.Role, Limit: int64(limit),
	})
	return int(n), err
}

// GetMemberByID fetches a single member row.
func (r *Repo) GetMemberByID(ctx context.Context, id string) (domain.Member, error) {
	row, err := r.q.GetMemberByID(ctx, id)
	if err != nil {
		return domain.Member{}, mapNotFound(err)
	}
	return toDomainMember(row)
}

// GetMemberByOrgUser looks up a member by (orgID, userID).
func (r *Repo) GetMemberByOrgUser(ctx context.Context, orgID, userID string) (domain.Member, error) {
	row, err := r.q.GetMemberByOrgUser(ctx, platformsqlc.GetMemberByOrgUserParams{
		OrgID:  orgID,
		UserID: &userID,
	})
	if err != nil {
		return domain.Member{}, mapNotFound(err)
	}
	return toDomainMember(row)
}

// GetMemberByOrgEmail looks up an invited member by (orgID, email).
func (r *Repo) GetMemberByOrgEmail(ctx context.Context, orgID, email string) (domain.Member, error) {
	row, err := r.q.GetMemberByOrgEmail(ctx, platformsqlc.GetMemberByOrgEmailParams{
		OrgID:        orgID,
		InvitedEmail: &email,
	})
	if err != nil {
		return domain.Member{}, mapNotFound(err)
	}
	return toDomainMember(row)
}

// UpdateMember rewrites the mutable fields of a membership row.
func (r *Repo) UpdateMember(ctx context.Context, m domain.Member) (domain.Member, error) {
	rolesJSON, err := encodeStringSliceJSON(m.Roles)
	if err != nil {
		return domain.Member{}, fmt.Errorf("encode roles: %w", err)
	}
	permsJSON, err := encodeStringSliceJSON(m.Permissions)
	if err != nil {
		return domain.Member{}, fmt.Errorf("encode permissions: %w", err)
	}
	row, err := r.q.UpdateMember(ctx, platformsqlc.UpdateMemberParams{
		ID:           m.ID,
		UserID:       m.UserID,
		InvitedEmail: m.InvitedEmail,
		InvitedName:  m.InvitedName,
		Roles:        rolesJSON,
		Permissions:  permsJSON,
		Status:       string(m.Status),
		UpdatedAt:    timeToEpochMS(m.UpdatedAt),
	})
	if err != nil {
		return domain.Member{}, mapNotFound(err)
	}
	return toDomainMember(row)
}

// DeleteMember removes a membership row.
func (r *Repo) DeleteMember(ctx context.Context, id string) error {
	return r.q.DeleteMember(ctx, id)
}

func toDomainMember(row platformsqlc.Member) (domain.Member, error) {
	roles, err := decodeStringSliceJSON(row.Roles)
	if err != nil {
		return domain.Member{}, fmt.Errorf("decode roles: %w", err)
	}
	perms, err := decodeStringSliceJSON(row.Permissions)
	if err != nil {
		return domain.Member{}, fmt.Errorf("decode permissions: %w", err)
	}
	return domain.Member{
		ID:           row.ID,
		OrgID:        row.OrgID,
		UserID:       row.UserID,
		InvitedEmail: row.InvitedEmail,
		InvitedName:  row.InvitedName,
		InvitedBy:    row.InvitedBy,
		Roles:        roles,
		Permissions:  perms,
		Status:       domain.MemberStatus(row.Status),
		UpdatedAt:    epochMSToTime(row.UpdatedAt),
	}, nil
}

func encodeStringSliceJSON(s []string) (string, error) {
	b, err := json.Marshal(ptr.OrEmpty(s))
	if err != nil {
		return "", err
	}
	return string(b), nil
}

func decodeStringSliceJSON(s string) ([]string, error) {
	if s == "" {
		return []string{}, nil
	}
	var out []string
	if err := json.Unmarshal([]byte(s), &out); err != nil {
		return nil, err
	}
	return out, nil
}

// IsVerifiedMemberEmail reports whether email is the verified address of an
// active member of the org.
func (r *Repo) IsVerifiedMemberEmail(ctx context.Context, orgID, email string) (bool, error) {
	return r.q.IsVerifiedMemberEmail(ctx, platformsqlc.IsVerifiedMemberEmailParams{OrgID: orgID, Email: email})
}
