// Package orgshandlers exposes the api module's organization endpoints.
package orgshandlers

import (
	"time"

	"github.com/runwisp/station-backend/internal/domain"
)

// OrganizationDTO is the JSON shape returned by every /orgs endpoint.
type OrganizationDTO struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	UpdatedAt time.Time `json:"updatedAt"`
}

func toOrganizationDTO(o domain.Organization) OrganizationDTO {
	return OrganizationDTO{ID: o.ID, Name: o.Name, UpdatedAt: o.UpdatedAt}
}

// CreateOrgInput is the JSON body for POST /api/v1/orgs.
type CreateOrgInput struct {
	Body struct {
		Name string `json:"name" minLength:"1" maxLength:"128" pattern:"\\S" patternDescription:"a name that isn't blank"`
	}
}

// CreateOrgOutput returns the new org.
type CreateOrgOutput struct {
	Body struct {
		Org OrganizationDTO `json:"org"`
	}
}

// OrgPathInput captures the {orgId} path param.
type OrgPathInput struct {
	OrgID string `path:"orgId"`
}

// DeleteOrgInput is DELETE /api/v1/orgs/{orgId}: the org and the owner's
// password confirming the delete.
type DeleteOrgInput struct {
	OrgID string `path:"orgId"`
	// A pointer, so the body is optional: a user without a password may send
	// none.
	Body *struct {
		// Password is the caller's password; a user without one (single
		// sign-on) leaves it out and must have signed in recently instead.
		Password string `json:"password,omitempty" required:"false"`
	}
}

// GetOrgOutput returns a single org.
type GetOrgOutput struct {
	Body struct {
		Org OrganizationDTO `json:"org"`
	}
}

// UpdateOrgInput captures {orgId} + the JSON body for PATCH /api/v1/orgs/{orgId}.
type UpdateOrgInput struct {
	OrgID string `path:"orgId"`
	Body  struct {
		Name string `json:"name" minLength:"1" maxLength:"128" pattern:"\\S" patternDescription:"a name that isn't blank"`
	}
}

// UpdateOrgOutput returns the updated org.
type UpdateOrgOutput struct {
	Body struct {
		Org OrganizationDTO `json:"org"`
	}
}
