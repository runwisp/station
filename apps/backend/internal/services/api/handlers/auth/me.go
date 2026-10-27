package authhandlers

import (
	"context"
	"net/http"

	"github.com/danielgtaylor/huma/v2"

	"github.com/runwisp/station-backend/internal/auth/middleware"
	"github.com/runwisp/station-backend/internal/platform/pagecursor"
)

// RegisterMe mounts GET /api/v1/me.
func RegisterMe(api huma.API, deps Deps) {
	huma.Register(api, huma.Operation{
		OperationID: "me-get",
		Method:      http.MethodGet,
		Path:        "/api/v1/me",
		Summary:     "Current user",
		Description: "Return the authenticated user, their organizations, the active org, and resolved permissions.",
		Tags:        []string{"me"},
	}, func(ctx context.Context, _ *MeInput) (*MeOutput, error) {
		sess, ok := middleware.SessionFromContext(ctx)
		if !ok {
			return nil, huma.Error401Unauthorized("You are not signed in.")
		}

		me, err := deps.Service.Me(ctx, sess)
		if err != nil {
			return nil, err
		}

		inst := deps.instance()
		if me.Operator {
			inst.UntrustedProxy = untrustedProxy(ctx)
		}
		return &MeOutput{Body: meBody(me, inst)}, nil
	})
}

// myOrgListSort names the one order the caller's orgs page in.
const myOrgListSort = "name"

// RegisterMyOrgs mounts GET /api/v1/me/orgs.
func RegisterMyOrgs(api huma.API, deps Deps) {
	huma.Register(api, huma.Operation{
		OperationID: "me-orgs-list",
		Method:      http.MethodGet,
		Path:        "/api/v1/me/orgs",
		Summary:     "List my organizations",
		Description: "One page of the organizations the caller is an active member of, by name.",
		Tags:        []string{"me"},
	}, func(ctx context.Context, in *ListMyOrgsInput) (*ListMyOrgsOutput, error) {
		sess, ok := middleware.SessionFromContext(ctx)
		if !ok {
			return nil, huma.Error401Unauthorized("You are not signed in.")
		}
		var afterName, afterID string
		if in.After != "" {
			if err := pagecursor.Decode(in.After, myOrgListSort, &afterName, &afterID); err != nil {
				return nil, huma.Error400BadRequest("invalid cursor")
			}
		}
		orgs, more, total, err := deps.Service.ListMyOrgs(ctx, sess, in.Q, afterName, afterID, in.Limit)
		if err != nil {
			return nil, err
		}
		out := &ListMyOrgsOutput{}
		out.Body.Orgs = orgsToDTOs(orgs)
		if more {
			last := orgs[len(orgs)-1]
			out.Body.NextCursor = pagecursor.Encode(myOrgListSort, last.Name, last.ID)
		}
		if total != nil {
			out.Body.SetTotal(*total)
		}
		return out, nil
	})
}
