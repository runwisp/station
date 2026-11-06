// Package membershandlers exposes the api module's member endpoints.
package membershandlers

import (
	"time"

	"github.com/runwisp/station-backend/internal/platform/pagecursor"
	"github.com/runwisp/station-backend/internal/services/api/orgmgmt"
)

// MemberUserDTO is the nested user projection. Only populated when the
// invite has been accepted (member.userId is set).
type MemberUserDTO struct {
	ID    string  `json:"id"`
	Name  string  `json:"name"`
	Email string  `json:"email"`
	Image *string `json:"image,omitempty"`
}

// MemberDTO is the JSON shape returned by every /members endpoint.
type MemberDTO struct {
	ID           string         `json:"id"`
	OrgID        string         `json:"orgId"`
	UserID       *string        `json:"userId,omitempty"`
	InvitedEmail *string        `json:"invitedEmail,omitempty"`
	InvitedName  *string        `json:"invitedName,omitempty"`
	Roles        []string       `json:"roles"`
	Permissions  []string       `json:"permissions"`
	Status       string         `json:"status"`
	LastOwner    bool           `json:"lastOwner" doc:"The org's only owner: they can't leave, be removed or be demoted until someone else is an owner"`
	User         *MemberUserDTO `json:"user,omitempty"`
	UpdatedAt    time.Time      `json:"updatedAt"`
}

func toMemberDTO(mu orgmgmt.MemberWithUser) MemberDTO {
	m := mu.Member
	roles := m.Roles
	if roles == nil {
		roles = []string{}
	}
	perms := m.Permissions
	if perms == nil {
		perms = []string{}
	}
	dto := MemberDTO{
		ID:           m.ID,
		OrgID:        m.OrgID,
		UserID:       m.UserID,
		InvitedEmail: m.InvitedEmail,
		InvitedName:  m.InvitedName,
		Roles:        roles,
		Permissions:  perms,
		Status:       string(m.Status),
		LastOwner:    mu.LastOwner,
		UpdatedAt:    m.UpdatedAt,
	}
	if mu.User != nil {
		dto.User = &MemberUserDTO{
			ID:    mu.User.ID,
			Name:  mu.User.Name,
			Email: mu.User.Email,
			Image: mu.User.Image,
		}
	}
	return dto
}

// ListMembersInput selects one page of the org's members, in join order.
type ListMembersInput struct {
	OrgID string `path:"orgId"`
	pagecursor.Params
	Q    string `query:"q" maxLength:"200" doc:"substring of the member's or the invite's name or email, any case"`
	Role string `query:"role" maxLength:"64" doc:"only members holding this role id"`
}

// ListMembersOutput is one page of members.
type ListMembersOutput struct {
	Body struct {
		Members []MemberDTO `json:"members"`
		pagecursor.Page
	}
}

// MyMemberInput names the org of the caller's own membership.
type MyMemberInput struct {
	OrgID string `path:"orgId"`
}

// MemberPathInput captures /orgs/{orgId}/members/{memberId}.
type MemberPathInput struct {
	OrgID    string `path:"orgId"`
	MemberID string `path:"memberId"`
}

// GetMemberOutput returns a single member.
type GetMemberOutput struct {
	Body struct {
		Member       MemberDTO `json:"member"`
		EmailEnabled bool      `json:"emailEnabled" doc:"whether the server can email invites (SMTP configured)"`
	}
}

// InviteMemberInput captures /orgs/{orgId}/members/invite.
type InviteMemberInput struct {
	OrgID string `path:"orgId"`
	Body  struct {
		Email       string   `json:"email"       format:"email"`
		Name        string   `json:"name,omitempty"`
		TimeZone    string   `json:"timeZone,omitempty" doc:"inviter's IANA time zone, used to print the expiry in the email; UTC when empty or unknown"`
		Roles       []string `json:"roles,omitempty"`
		Permissions []string `json:"permissions,omitempty"`
	}
}

// InviteMemberOutput carries the accept link only when email is not configured.
type InviteMemberOutput struct {
	Body struct {
		InviteURL string `json:"inviteUrl,omitempty" doc:"accept link to send to the invitee; present only when the server could not email it (SMTP not configured)"`
	}
}

// InviteLinkOutput carries a pending invite's new accept link.
type InviteLinkOutput struct {
	Body struct {
		InviteURL string `json:"inviteUrl" doc:"accept link to send to the invitee; root-relative while the station knows no dashboard URL"`
	}
}

// UpdateMemberInput captures the member ID + new roles/permissions.
type UpdateMemberInput struct {
	OrgID    string `path:"orgId"`
	MemberID string `path:"memberId"`
	Body     struct {
		Roles       []string `json:"roles"`
		Permissions []string `json:"permissions"`
	}
}

// UpdateMemberOutput returns the updated row.
type UpdateMemberOutput struct {
	Body struct {
		Member MemberDTO `json:"member"`
	}
}

// DeleteMemberInput is the same as MemberPathInput.
type DeleteMemberInput = MemberPathInput

// DeleteMemberOutput is empty (204).
type DeleteMemberOutput struct{}
