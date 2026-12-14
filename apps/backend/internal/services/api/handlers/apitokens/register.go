package apitokenshandlers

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

// Register mounts every /api/v1/orgs/{orgId}/api-tokens operation on api. All
// require org.manage.tokens; an API-token session can never manage tokens (see
// orgmgmt.CreateAPIToken), only a signed-in user.
// apiTokenListSort names the one order the token list pages in.
const apiTokenListSort = "id.desc"

func Register(api huma.API, deps Deps) {
	meta := map[string]any{
		middleware.MetaPermissions:      []string{"org.manage.tokens"},
		middleware.MetaRequireActiveOrg: true,
	}

	huma.Register(api, huma.Operation{
		OperationID: "api-tokens-list",
		Method:      http.MethodGet,
		Path:        "/api/v1/orgs/{orgId}/api-tokens",
		Summary:     "List API tokens",
		Tags:        []string{"api-tokens"},
		Metadata:    meta,
	}, func(ctx context.Context, in *ListAPITokensInput) (*ListAPITokensOutput, error) {
		var after string
		if err := pagecursor.Decode(in.After, apiTokenListSort, &after); err != nil {
			return nil, huma.Error400BadRequest("invalid cursor")
		}
		tokens, more, total, err := deps.Service.ListAPITokens(ctx, in.OrgID, after, in.Limit)
		if err != nil {
			return nil, err
		}
		out := &ListAPITokensOutput{}
		out.Body.Tokens = make([]APITokenDTO, len(tokens))
		for i, t := range tokens {
			out.Body.Tokens[i] = toAPITokenDTO(t)
		}
		if more {
			out.Body.NextCursor = pagecursor.Encode(apiTokenListSort, tokens[len(tokens)-1].ID)
		}
		if total != nil {
			out.Body.SetTotal(*total)
		}
		return out, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "api-tokens-create",
		Method:      http.MethodPost,
		Path:        "/api/v1/orgs/{orgId}/api-tokens",
		Summary:     "Create an API token",
		Description: "Returns the plaintext token *once*. Send it as `Authorization: Bearer rwapi_...`. " +
			"Permissions are fixed at creation and must be a subset of the caller's own.",
		Tags:     []string{"api-tokens"},
		Metadata: meta,
	}, func(ctx context.Context, in *CreateAPITokenInput) (*CreateAPITokenOutput, error) {
		sess, ok := middleware.SessionFromContext(ctx)
		if !ok {
			return nil, huma.Error401Unauthorized("You are not signed in.")
		}
		t, plain, err := deps.Service.CreateAPIToken(ctx, sess, in.OrgID, in.Body.Name, in.Body.Permissions, in.Body.ExpiresInDays)
		if err != nil {
			return nil, mapErr(err)
		}
		out := &CreateAPITokenOutput{}
		out.Body.Token = plain
		out.Body.Record = toAPITokenDTO(t)
		return out, nil
	})

	huma.Register(api, huma.Operation{
		OperationID:   "api-tokens-revoke",
		Method:        http.MethodDelete,
		Path:          "/api/v1/orgs/{orgId}/api-tokens/{tokenId}",
		Summary:       "Revoke an API token",
		Description:   "Someone else's token needs every permission it has.",
		Tags:          []string{"api-tokens"},
		DefaultStatus: http.StatusNoContent,
		Metadata:      meta,
	}, func(ctx context.Context, in *RevokeAPITokenInput) (*RevokeAPITokenOutput, error) {
		sess, ok := middleware.SessionFromContext(ctx)
		if !ok {
			return nil, huma.Error401Unauthorized("You are not signed in.")
		}
		err := deps.Service.RevokeAPIToken(ctx, sess, in.OrgID, in.TokenID)
		if errors.Is(err, orgmgmt.ErrPermissionNotHeld) {
			return nil, huma.Error403Forbidden("Someone else's token can only be revoked by a member with all its access: " +
				rbac.PermissionLabel(httpx.ErrDetail(err, orgmgmt.ErrPermissionNotHeld)))
		}
		if err != nil {
			return nil, mapErr(err)
		}
		return &RevokeAPITokenOutput{}, nil
	})
}

func mapErr(err error) error {
	switch {
	case errors.Is(err, orgmgmt.ErrAPITokenNotFound):
		return huma.Error404NotFound("API token not found.")
	case errors.Is(err, orgmgmt.ErrInvalidPermission):
		return huma.Error400BadRequest("Unknown permission: " + httpx.ErrDetail(err, orgmgmt.ErrInvalidPermission))
	case errors.Is(err, orgmgmt.ErrPermissionNotHeld):
		return huma.Error403Forbidden("A token can't have access you don't have yourself: " +
			rbac.PermissionLabel(httpx.ErrDetail(err, orgmgmt.ErrPermissionNotHeld)))
	case errors.Is(err, orgmgmt.ErrAPITokenLimit):
		return huma.Error403Forbidden("This organization already has as many unexpired API tokens as it may. Revoke one first.")
	case errors.Is(err, orgmgmt.ErrAPITokenCreator):
		return huma.Error403Forbidden("An API token can't create API tokens. Sign in to create one.")
	default:
		return err
	}
}
