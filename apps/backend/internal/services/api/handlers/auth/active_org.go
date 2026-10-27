package authhandlers

import (
	"context"
	"errors"
	"net/http"

	"github.com/danielgtaylor/huma/v2"

	"github.com/runwisp/station-backend/internal/auth/middleware"
	"github.com/runwisp/station-backend/internal/core"
	authsvc "github.com/runwisp/station-backend/internal/services/api/auth"
)

// RegisterSetActiveOrg mounts POST /api/v1/me/active-org.
func RegisterSetActiveOrg(api huma.API, deps Deps) {
	huma.Register(api, huma.Operation{
		OperationID: "me-set-active-org",
		Method:      http.MethodPost,
		Path:        "/api/v1/me/active-org",
		Summary:     "Switch active organization",
		Description: "Set the session's active organization and refresh the cached permission set.",
		Tags:        []string{"me"},
	}, func(ctx context.Context, in *SetActiveOrgInput) (*SetActiveOrgOutput, error) {
		sess, ok := middleware.SessionFromContext(ctx)
		if !ok {
			return nil, huma.Error401Unauthorized("You are not signed in.")
		}

		me, err := deps.Service.SetActiveOrg(ctx, sess, in.Body.OrgID)
		switch {
		case errors.Is(err, authsvc.ErrNotMember):
			return nil, huma.Error403Forbidden("You are not an active member of this organization.")
		case errors.Is(err, core.ErrOrgDeleted):
			return nil, huma.Error410Gone("This organization has been deleted.")
		case err != nil:
			return nil, err
		}

		return &SetActiveOrgOutput{Body: meBody(me, deps.instance())}, nil
	})
}
