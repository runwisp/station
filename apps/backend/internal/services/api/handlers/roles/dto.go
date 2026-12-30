// Package roleshandlers exposes the api module's role endpoints.
package roleshandlers

import (
	"time"

	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/platform/pagecursor"
	"github.com/runwisp/station-backend/internal/platform/ptr"
	"github.com/runwisp/station-backend/internal/services/api/orgmgmt"
)

// RoleDTO is the JSON shape returned by every /roles endpoint.
type RoleDTO struct {
	ID          string    `json:"id"`
	OrgID       string    `json:"orgId"`
	Name        string    `json:"name"`
	Description string    `json:"description"`
	Permissions []string  `json:"permissions"`
	UpdatedAt   time.Time `json:"updatedAt"`
	// MemberCount is how many members (pending invites included) hold the
	// role. A role still held can't be deleted.
	MemberCount  int `json:"memberCount"`
	InvitedCount int `json:"invitedCount" doc:"how many of memberCount are pending invites"`
}

func toRoleDTO(r domain.Role, holders orgmgmt.RoleHolders) RoleDTO {
	return RoleDTO{
		ID:           r.ID,
		OrgID:        r.OrgID,
		Name:         r.Name,
		Description:  r.Description,
		Permissions:  ptr.OrEmpty(r.Permissions),
		UpdatedAt:    r.UpdatedAt,
		MemberCount:  holders.Members,
		InvitedCount: holders.Invited,
	}
}

// ListRolesInput selects one page of an org's roles, in name order.
type ListRolesInput struct {
	OrgID string `path:"orgId"`
	pagecursor.Params
	Q string `query:"q" maxLength:"200" doc:"Substring of the name or description, any case"`
}

// ListRolesOutput returns one page of an org's roles.
type ListRolesOutput struct {
	Body struct {
		Roles []RoleDTO `json:"roles"`
		pagecursor.Page
	}
}

// CreateRoleInput captures the orgId path param + the JSON body.
type CreateRoleInput struct {
	OrgID string `path:"orgId"`
	Body  struct {
		Name        string   `json:"name"        minLength:"1" maxLength:"64" pattern:"\\S" patternDescription:"a name that isn't blank"`
		Description string   `json:"description,omitempty"`
		Permissions []string `json:"permissions"`
	}
}

// CreateRoleOutput returns the new role.
type CreateRoleOutput struct {
	Body struct {
		Role RoleDTO `json:"role"`
	}
}

// RolePathInput captures /orgs/{orgId}/roles/{roleId}.
type RolePathInput struct {
	OrgID  string `path:"orgId"`
	RoleID string `path:"roleId"`
}

// GetRoleOutput returns a single role.
type GetRoleOutput struct {
	Body struct {
		Role RoleDTO `json:"role"`
	}
}

// UpdateRoleInput captures /orgs/{orgId}/roles/{roleId} + the JSON body.
type UpdateRoleInput struct {
	OrgID  string `path:"orgId"`
	RoleID string `path:"roleId"`
	Body   struct {
		Name        string   `json:"name"        minLength:"1" maxLength:"64" pattern:"\\S" patternDescription:"a name that isn't blank"`
		Description string   `json:"description,omitempty"`
		Permissions []string `json:"permissions"`
	}
}

// UpdateRoleOutput returns the updated role.
type UpdateRoleOutput struct {
	Body struct {
		Role RoleDTO `json:"role"`
	}
}

// DeleteRoleInput is identical to RolePathInput.
type DeleteRoleInput = RolePathInput

// DeleteRoleOutput is empty (204).
type DeleteRoleOutput struct{}
