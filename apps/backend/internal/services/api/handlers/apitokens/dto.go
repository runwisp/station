// Package apitokenshandlers exposes the org API-token management endpoints
// (list / create / revoke). Bearer authentication itself lives in
// internal/auth/middleware.
package apitokenshandlers

import (
	"time"

	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/platform/pagecursor"
	"github.com/runwisp/station-backend/internal/platform/ptr"
)

// APITokenDTO is the list/create projection of a token. The plaintext is only
// ever returned by CreateAPITokenOutput.
type APITokenDTO struct {
	ID          string     `json:"id"`
	Name        string     `json:"name"`
	Hint        string     `json:"hint"`
	CreatedBy   string     `json:"createdBy"`
	Permissions []string   `json:"permissions"`
	CreatedAt   time.Time  `json:"createdAt"`
	LastUsedAt  *time.Time `json:"lastUsedAt,omitempty"`
	ExpiresAt   *time.Time `json:"expiresAt,omitempty"`
}

func toAPITokenDTO(t domain.APIToken) APITokenDTO {
	return APITokenDTO{
		ID:          t.ID,
		Name:        t.Name,
		Hint:        t.Hint,
		CreatedBy:   t.CreatedBy,
		Permissions: ptr.OrEmpty(t.Permissions),
		CreatedAt:   t.CreatedAt,
		LastUsedAt:  t.LastUsedAt,
		ExpiresAt:   t.ExpiresAt,
	}
}

// ListAPITokensInput captures /orgs/{orgId}/api-tokens.
type ListAPITokensInput struct {
	OrgID string `path:"orgId"`
	pagecursor.Params
}

// ListAPITokensOutput returns one page of the org's tokens, newest first.
type ListAPITokensOutput struct {
	Body struct {
		Tokens []APITokenDTO `json:"tokens"`
		pagecursor.Page
	}
}

// CreateAPITokenInput captures /orgs/{orgId}/api-tokens. Permissions must be
// a subset of the caller's own; ExpiresInDays omitted/0 = never expires.
type CreateAPITokenInput struct {
	OrgID string `path:"orgId"`
	Body  struct {
		Name          string   `json:"name" minLength:"1" maxLength:"64" pattern:"\\S" patternDescription:"a name that isn't blank"`
		Permissions   []string `json:"permissions" minItems:"1"`
		ExpiresInDays int      `json:"expiresInDays,omitempty" minimum:"0" maximum:"3650"`
	}
}

// CreateAPITokenOutput returns the plaintext token exactly once.
type CreateAPITokenOutput struct {
	Body struct {
		Token  string      `json:"token"`
		Record APITokenDTO `json:"record"`
	}
}

// RevokeAPITokenInput captures /orgs/{orgId}/api-tokens/{tokenId}.
type RevokeAPITokenInput struct {
	OrgID   string `path:"orgId"`
	TokenID string `path:"tokenId"`
}

// RevokeAPITokenOutput is empty (204).
type RevokeAPITokenOutput struct{}
