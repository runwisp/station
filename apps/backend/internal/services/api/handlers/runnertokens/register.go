package runnertokenshandlers

import (
	"context"
	"errors"
	"net/http"

	"github.com/danielgtaylor/huma/v2"

	"github.com/runwisp/station-backend/internal/auth/middleware"
	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/platform/pagecursor"
	"github.com/runwisp/station-backend/internal/services/api/runnermgmt"
)

// Deps is the bundle of collaborators every handler in this package needs.
type Deps struct {
	Service *runnermgmt.Service
	// Users names each token's creator; nil leaves the names out.
	Users core.UserNamer
}

// Register mounts every /api/v1/orgs/{orgId}/runners/{runnerId}/tokens
// operation on api.
func Register(api huma.API, deps Deps) {
	registerList(api, deps)
	registerMint(api, deps)
	registerRevoke(api, deps)
}

func registerList(api huma.API, deps Deps) {
	huma.Register(api, huma.Operation{
		OperationID: "runner-tokens-list",
		Method:      http.MethodGet,
		Path:        "/api/v1/orgs/{orgId}/runners/{runnerId}/tokens",
		Summary:     "List runner tokens",
		Tags:        []string{"runner-tokens"},
		Metadata: map[string]any{
			middleware.MetaPermissions: []string{"runners.manage.tokens"},
		},
	}, func(ctx context.Context, in *ListTokensInput) (*ListTokensOutput, error) {
		var after *domain.RunnerPageKey
		if in.After != "" {
			at, hash, err := pagecursor.DecodeAt(in.After, tokenListSort)
			if err != nil {
				return nil, huma.Error400BadRequest("invalid cursor")
			}
			after = &domain.RunnerPageKey{At: at, ID: hash}
		}
		tokens, more, total, err := deps.Service.ListTokens(ctx, in.OrgID, in.RunnerID, after, in.Limit)
		if err != nil {
			return nil, mapErr(err)
		}
		names := creatorNames(ctx, deps.Users, tokens)
		out := &ListTokensOutput{}
		out.Body.Tokens = make([]RunnerTokenDTO, len(tokens))
		for i, t := range tokens {
			out.Body.Tokens[i] = toTokenDTO(t, names)
		}
		if more {
			last := tokens[len(tokens)-1]
			out.Body.NextCursor = pagecursor.EncodeAt(tokenListSort, last.CreatedAt, last.Hash)
		}
		if total != nil {
			out.Body.SetTotal(*total)
		}
		return out, nil
	})
}

// tokenListSort names the token list's order in its cursors.
const tokenListSort = "created.desc"

func registerMint(api huma.API, deps Deps) {
	huma.Register(api, huma.Operation{
		OperationID: "runner-tokens-mint",
		Method:      http.MethodPost,
		Path:        "/api/v1/orgs/{orgId}/runners/{runnerId}/tokens",
		Summary:     "Mint a runner token",
		Description: "Returns the plaintext token *once*. The hash is stored; the plaintext is never recoverable.",
		Tags:        []string{"runner-tokens"},
		Metadata: map[string]any{
			middleware.MetaPermissions: []string{"runners.manage.tokens"},
		},
	}, func(ctx context.Context, in *MintTokenInput) (*MintTokenOutput, error) {
		sess, _ := middleware.SessionFromContext(ctx)
		r, err := deps.Service.MintToken(ctx, in.OrgID, in.RunnerID, sess.UserID, in.Body.ExpiresInDays, in.Body.RevokeOthers)
		if err != nil {
			return nil, mapErr(err)
		}
		out := &MintTokenOutput{}
		out.Body.Token = r.Token
		out.Body.Hash = r.Hash
		out.Body.Hint = r.Hint
		out.Body.ExpiresAt = r.ExpiresAt
		out.Body.Record = toTokenDTO(domain.RunnerToken{
			Hash:      r.Hash,
			RunnerID:  in.RunnerID,
			Hint:      r.Hint,
			ExpiresAt: r.ExpiresAt,
			CreatedBy: sess.UserID,
		}, nil)
		return out, nil
	})
}

func registerRevoke(api huma.API, deps Deps) {
	huma.Register(api, huma.Operation{
		OperationID:   "runner-tokens-revoke",
		Method:        http.MethodDelete,
		Path:          "/api/v1/orgs/{orgId}/runners/{runnerId}/tokens/{hash}",
		Summary:       "Revoke a runner token",
		Tags:          []string{"runner-tokens"},
		DefaultStatus: http.StatusNoContent,
		Metadata: map[string]any{
			middleware.MetaPermissions: []string{"runners.manage.tokens"},
		},
	}, func(ctx context.Context, in *RevokeTokenInput) (*RevokeTokenOutput, error) {
		if err := deps.Service.RevokeToken(ctx, in.OrgID, in.RunnerID, in.Hash); err != nil {
			return nil, mapErr(err)
		}
		return &RevokeTokenOutput{}, nil
	})
}

func mapErr(err error) error {
	switch {
	case errors.Is(err, runnermgmt.ErrRunnerNotFound):
		return huma.Error404NotFound("Runner not found.")
	case errors.Is(err, runnermgmt.ErrTokenNotFound):
		return huma.Error404NotFound("Token not found.")
	case errors.Is(err, runnermgmt.ErrTokenLimit):
		return huma.Error403Forbidden("This runner already has as many unexpired tokens as it may. Revoke one first.")
	default:
		return err
	}
}

// creatorNames names the tokens' creators. A failed lookup only costs the
// names.
func creatorNames(ctx context.Context, users core.UserNamer, tokens []domain.RunnerToken) map[string]string {
	if users == nil {
		return nil
	}
	ids := make([]string, 0, len(tokens))
	for _, t := range tokens {
		if t.CreatedBy != "" {
			ids = append(ids, t.CreatedBy)
		}
	}
	names, err := users.UserNames(ctx, ids)
	if err != nil {
		return nil
	}
	return names
}
