package orgshandlers

import (
	"context"
	"errors"
	"net/http"

	"github.com/danielgtaylor/huma/v2"

	"github.com/runwisp/station-backend/internal/auth/middleware"
	"github.com/runwisp/station-backend/internal/auth/password"
	"github.com/runwisp/station-backend/internal/services/api/orgmgmt"
)

// Deps is the bundle of collaborators every handler in this package needs.
type Deps struct {
	Service *orgmgmt.Service
}

// Register mounts every /api/v1/orgs operation, and account deletion, on api.
func Register(api huma.API, deps Deps) {
	registerCreate(api, deps)
	registerGet(api, deps)
	registerUpdate(api, deps)
	registerLeave(api, deps)
	registerDelete(api, deps)
	registerDeleteAccount(api, deps)
	registerDeleteBlockers(api, deps)
}

func registerCreate(api huma.API, deps Deps) {
	huma.Register(api, huma.Operation{
		OperationID: "orgs-create",
		Method:      http.MethodPost,
		Path:        "/api/v1/orgs",
		Summary:     "Create an organization",
		Description: "Create an organization, seed default roles, provision the per-org database, and switch the session's active org.",
		Tags:        []string{"orgs"},
	}, func(ctx context.Context, in *CreateOrgInput) (*CreateOrgOutput, error) {
		sess, ok := middleware.SessionFromContext(ctx)
		if !ok {
			return nil, huma.Error401Unauthorized("You are not signed in.")
		}
		org, err := deps.Service.CreateOrg(ctx, sess, in.Body.Name)
		if err != nil {
			return nil, mapOrgError(err)
		}
		out := &CreateOrgOutput{}
		out.Body.Org = toOrganizationDTO(org)
		return out, nil
	})
}

func registerGet(api huma.API, deps Deps) {
	huma.Register(api, huma.Operation{
		OperationID: "orgs-get",
		Method:      http.MethodGet,
		Path:        "/api/v1/orgs/{orgId}",
		Summary:     "Get organization",
		Tags:        []string{"orgs"},
		Metadata: map[string]any{
			middleware.MetaPermissions:      []string{"org.read"},
			middleware.MetaRequireActiveOrg: true,
		},
	}, func(ctx context.Context, in *OrgPathInput) (*GetOrgOutput, error) {
		org, err := deps.Service.GetOrg(ctx, in.OrgID)
		if err != nil {
			return nil, mapOrgError(err)
		}
		out := &GetOrgOutput{}
		out.Body.Org = toOrganizationDTO(org)
		return out, nil
	})
}

func registerUpdate(api huma.API, deps Deps) {
	huma.Register(api, huma.Operation{
		OperationID: "orgs-update",
		Method:      http.MethodPatch,
		Path:        "/api/v1/orgs/{orgId}",
		Summary:     "Update organization",
		Tags:        []string{"orgs"},
		Metadata: map[string]any{
			middleware.MetaPermissions:      []string{"org.manage.settings"},
			middleware.MetaRequireActiveOrg: true,
		},
	}, func(ctx context.Context, in *UpdateOrgInput) (*UpdateOrgOutput, error) {
		org, err := deps.Service.UpdateOrg(ctx, in.OrgID, in.Body.Name)
		if err != nil {
			return nil, mapOrgError(err)
		}
		out := &UpdateOrgOutput{}
		out.Body.Org = toOrganizationDTO(org)
		return out, nil
	})
}

