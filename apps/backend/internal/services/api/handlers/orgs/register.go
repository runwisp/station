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

func registerLeave(api huma.API, deps Deps) {
	huma.Register(api, huma.Operation{
		OperationID:   "orgs-leave",
		Method:        http.MethodPost,
		Path:          "/api/v1/orgs/{orgId}/leave",
		Summary:       "Leave organization",
		Description:   "Remove the signed-in user's own membership. The org's last owner can't leave.",
		Tags:          []string{"orgs"},
		DefaultStatus: http.StatusNoContent,
		// No permission: any member may leave, even one holding none. The
		// middleware still pins {orgId} to the session's active org.
	}, func(ctx context.Context, in *OrgPathInput) (*struct{}, error) {
		sess, ok := middleware.SessionFromContext(ctx)
		if !ok {
			return nil, huma.Error401Unauthorized("You are not signed in.")
		}
		if sess.APIToken {
			return nil, huma.Error403Forbidden("An API token can't leave an organization.")
		}
		switch err := deps.Service.LeaveOrg(ctx, sess, in.OrgID); {
		case errors.Is(err, orgmgmt.ErrLastOwner):
			return nil, huma.Error409Conflict("You're the last owner. Make someone else an owner first.")
		case errors.Is(err, orgmgmt.ErrMemberNotFound):
			return nil, huma.Error404NotFound("You are not a member of this organization.")
		default:
			return nil, err
		}
	})
}

func registerDelete(api huma.API, deps Deps) {
	huma.Register(api, huma.Operation{
		OperationID:   "orgs-delete",
		Method:        http.MethodDelete,
		Path:          "/api/v1/orgs/{orgId}",
		Summary:       "Delete organization",
		Description:   "Delete the organization with all its runners, tasks, runs, log archives and members. Owners only, after checking their password (for a user without one, that they signed in within the last 10 minutes). Its requests answer 410 at once; its data is removed in the background.",
		Tags:          []string{"orgs"},
		DefaultStatus: http.StatusNoContent,
		// No permission metadata: the service checks for an owner itself.
	}, func(ctx context.Context, in *DeleteOrgInput) (*struct{}, error) {
		sess, ok := middleware.SessionFromContext(ctx)
		if !ok {
			return nil, huma.Error401Unauthorized("You are not signed in.")
		}
		if sess.APIToken {
			return nil, huma.Error403Forbidden("An API token can't delete an organization.")
		}
		pw := ""
		if in.Body != nil {
			pw = in.Body.Password
		}
		switch err := deps.Service.DeleteOrg(ctx, sess, in.OrgID, pw); {
		case errors.Is(err, password.ErrTooManyAttempts):
			return nil, huma.Error429TooManyRequests("Too many password attempts. Try again in a few minutes.")
		case errors.Is(err, orgmgmt.ErrWrongPassword):
			// Not 403: the dash treats 403 as a missing permission.
			return nil, huma.Error422UnprocessableEntity("Incorrect password.")
		case errors.Is(err, orgmgmt.ErrSignInTooOld):
			return nil, huma.Error422UnprocessableEntity("Sign in again, then delete the organization within 10 minutes.")
		case errors.Is(err, orgmgmt.ErrNotOwner):
			return nil, huma.Error403Forbidden("Only an owner can delete the organization.")
		case errors.Is(err, orgmgmt.ErrMemberNotFound):
			return nil, huma.Error404NotFound("You are not a member of this organization.")
		default:
			return nil, err
		}
	})
}

func mapOrgError(err error) error {
	switch {
	case errors.Is(err, orgmgmt.ErrOrgNotFound):
		return huma.Error404NotFound("Organization not found.")
	case errors.Is(err, orgmgmt.ErrOrgLimit):
		return huma.Error403Forbidden("You already own as many organizations as this station allows.")
	case errors.Is(err, orgmgmt.ErrProvisioningFailed):
		return huma.Error500InternalServerError("Couldn't set up the organization. Try again.", err)
	default:
		return err
	}
}
