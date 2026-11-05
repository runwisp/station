package roleshandlers

import (
	"context"
	"errors"
	"net/http"

	"github.com/danielgtaylor/huma/v2"

	"github.com/runwisp/station-backend/internal/auth/middleware"
	"github.com/runwisp/station-backend/internal/platform/httpx"
	"github.com/runwisp/station-backend/internal/platform/pagecursor"
	"github.com/runwisp/station-backend/internal/rbac"
	"github.com/runwisp/station-backend/internal/services/api/orgmgmt"
)

// Deps is the bundle of collaborators every handler in this package needs.
type Deps struct {
	Service *orgmgmt.Service
}

// Register mounts every /api/v1/orgs/{orgId}/roles operation on api.
func Register(api huma.API, deps Deps) {
	registerList(api, deps)
	registerCreate(api, deps)
	registerGet(api, deps)
	registerUpdate(api, deps)
	registerDelete(api, deps)
}

func registerList(api huma.API, deps Deps) {
	huma.Register(api, huma.Operation{
		OperationID: "roles-list",
		Method:      http.MethodGet,
		Path:        "/api/v1/orgs/{orgId}/roles",
		Summary:     "List roles",
		Tags:        []string{"roles"},
		Metadata: map[string]any{
			middleware.MetaPermissions:      []string{"members.read"},
			middleware.MetaRequireActiveOrg: true,
		},
	}, func(ctx context.Context, in *ListRolesInput) (*ListRolesOutput, error) {
		var after string
		if in.After != "" {
			if err := pagecursor.Decode(in.After, roleListSort, &after); err != nil {
				return nil, huma.Error400BadRequest("invalid cursor")
			}
		}
		roles, more, total, err := deps.Service.ListRoles(ctx, in.OrgID, in.Q, after, in.Limit)
		if err != nil {
			return nil, err
		}
		ids := make([]string, len(roles))
		for i, r := range roles {
			ids[i] = r.ID
		}
		counts, err := deps.Service.RoleMemberCounts(ctx, in.OrgID, ids...)
		if err != nil {
			return nil, err
		}
		out := &ListRolesOutput{}
		out.Body.Roles = make([]RoleDTO, len(roles))
		for i, r := range roles {
			out.Body.Roles[i] = toRoleDTO(r, counts[r.ID])
		}
		if more {
			out.Body.NextCursor = pagecursor.Encode(roleListSort, roles[len(roles)-1].Name)
		}
		if total != nil {
			out.Body.SetTotal(*total)
		}
		return out, nil
	})
}

// roleListSort names the one order the role list pages in.
const roleListSort = "name"

func registerCreate(api huma.API, deps Deps) {
	huma.Register(api, huma.Operation{
		OperationID: "roles-create",
		Method:      http.MethodPost,
		Path:        "/api/v1/orgs/{orgId}/roles",
		Summary:     "Create role",
		Tags:        []string{"roles"},
		Metadata: map[string]any{
			middleware.MetaPermissions:      []string{"org.manage.roles"},
			middleware.MetaRequireActiveOrg: true,
		},
	}, func(ctx context.Context, in *CreateRoleInput) (*CreateRoleOutput, error) {
		sess, err := middleware.RequireSession(ctx)
		if err != nil {
			return nil, err
		}
		role, err := deps.Service.CreateRole(ctx, sess, in.OrgID, in.Body.Name, in.Body.Description, in.Body.Permissions)
		if err != nil {
			return nil, mapRoleError(err)
		}
		out := &CreateRoleOutput{}
		out.Body.Role = toRoleDTO(role, orgmgmt.RoleHolders{})
		return out, nil
	})
}

func registerGet(api huma.API, deps Deps) {
	huma.Register(api, huma.Operation{
		OperationID: "roles-get",
		Method:      http.MethodGet,
		Path:        "/api/v1/orgs/{orgId}/roles/{roleId}",
		Summary:     "Get role",
		Tags:        []string{"roles"},
		Metadata: map[string]any{
			middleware.MetaPermissions:      []string{"members.read"},
			middleware.MetaRequireActiveOrg: true,
		},
	}, func(ctx context.Context, in *RolePathInput) (*GetRoleOutput, error) {
		role, err := deps.Service.GetRole(ctx, in.OrgID, in.RoleID)
		if err != nil {
			return nil, mapRoleError(err)
		}
		counts, err := deps.Service.RoleMemberCounts(ctx, in.OrgID, role.ID)
		if err != nil {
			return nil, err
		}
		out := &GetRoleOutput{}
		out.Body.Role = toRoleDTO(role, counts[role.ID])
		return out, nil
	})
}

func registerUpdate(api huma.API, deps Deps) {
	huma.Register(api, huma.Operation{
		OperationID: "roles-update",
		Method:      http.MethodPatch,
		Path:        "/api/v1/orgs/{orgId}/roles/{roleId}",
		Summary:     "Update role",
		Tags:        []string{"roles"},
		Metadata: map[string]any{
			middleware.MetaPermissions:      []string{"org.manage.roles"},
			middleware.MetaRequireActiveOrg: true,
		},
	}, func(ctx context.Context, in *UpdateRoleInput) (*UpdateRoleOutput, error) {
		sess, err := middleware.RequireSession(ctx)
		if err != nil {
			return nil, err
		}
		role, err := deps.Service.UpdateRole(ctx, sess, in.OrgID, in.RoleID, in.Body.Name, in.Body.Description, in.Body.Permissions)
		if err != nil {
			return nil, mapRoleError(err)
		}
		counts, err := deps.Service.RoleMemberCounts(ctx, in.OrgID, role.ID)
		if err != nil {
			return nil, err
		}
		out := &UpdateRoleOutput{}
		out.Body.Role = toRoleDTO(role, counts[role.ID])
		return out, nil
	})
}

func registerDelete(api huma.API, deps Deps) {
	huma.Register(api, huma.Operation{
		OperationID:   "roles-delete",
		Method:        http.MethodDelete,
		Path:          "/api/v1/orgs/{orgId}/roles/{roleId}",
		Summary:       "Delete role",
		Tags:          []string{"roles"},
		DefaultStatus: http.StatusNoContent,
		Metadata: map[string]any{
			middleware.MetaPermissions:      []string{"org.manage.roles"},
			middleware.MetaRequireActiveOrg: true,
		},
	}, func(ctx context.Context, in *DeleteRoleInput) (*DeleteRoleOutput, error) {
		sess, err := middleware.RequireSession(ctx)
		if err != nil {
			return nil, err
		}
		if err := deps.Service.DeleteRole(ctx, sess, in.OrgID, in.RoleID); err != nil {
			return nil, mapRoleError(err)
		}
		return &DeleteRoleOutput{}, nil
	})
}

func mapRoleError(err error) error {
	switch {
	case errors.Is(err, orgmgmt.ErrRoleNotFound):
		return huma.Error404NotFound("Role not found.")
	case errors.Is(err, orgmgmt.ErrRoleNameTaken):
		return huma.Error409Conflict("A role with this name already exists.")
	case errors.Is(err, orgmgmt.ErrInvalidPermission):
		return huma.Error400BadRequest("Unknown permission: " + httpx.ErrDetail(err, orgmgmt.ErrInvalidPermission))
	case errors.Is(err, orgmgmt.ErrRoleStillAssigned):
		return huma.Error409Conflict("Members still have this role. Give them another role before deleting it.")
	case errors.Is(err, orgmgmt.ErrRoleLimit):
		return huma.Error403Forbidden("This organization already has as many roles as it may. Delete one first.")
	case errors.Is(err, orgmgmt.ErrSelfEdit):
		return huma.Error409Conflict("You can't change a role you hold. Ask another owner.")
	case errors.Is(err, orgmgmt.ErrUnlicensed):
		return huma.Error403Forbidden("Creating and editing roles needs a license. The installation's operator can add one on the Station page.")
	case errors.Is(err, orgmgmt.ErrPermissionNotHeld):
		return huma.Error403Forbidden("A role can't carry access you don't have yourself: " +
			rbac.PermissionLabel(httpx.ErrDetail(err, orgmgmt.ErrPermissionNotHeld)))
	default:
		return err
	}
}
