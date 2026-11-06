// Package runnertokenshandlers exposes the api module's runner-token endpoints.
package runnertokenshandlers

import (
	"time"

	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/platform/pagecursor"
)

// RunnerTokenDTO is the JSON shape returned by every list/get endpoint. The
// plaintext token is never serialized here, only by MintTokenOutput.
type RunnerTokenDTO struct {
	Hash       string     `json:"hash"`
	RunnerID   string     `json:"runnerId"`
	Hint       string     `json:"hint"`
	CreatedAt  time.Time  `json:"createdAt"`
	LastUsedAt *time.Time `json:"lastUsedAt,omitempty"`
	ExpiresAt  time.Time  `json:"expiresAt"`
	// CreatedBy is the minting user's id, CreatedByName their name (empty
	// for a deleted user).
	CreatedBy     string `json:"createdBy,omitempty"`
	CreatedByName string `json:"createdByName,omitempty"`
}

func toTokenDTO(t domain.RunnerToken, names map[string]string) RunnerTokenDTO {
	return RunnerTokenDTO{
		Hash:          t.Hash,
		RunnerID:      t.RunnerID,
		Hint:          t.Hint,
		CreatedAt:     t.CreatedAt,
		LastUsedAt:    t.LastUsedAt,
		ExpiresAt:     t.ExpiresAt,
		CreatedBy:     t.CreatedBy,
		CreatedByName: names[t.CreatedBy],
	}
}

// ListTokensInput selects one page of a runner's tokens, newest first.
type ListTokensInput struct {
	OrgID    string `path:"orgId"`
	RunnerID string `path:"runnerId"`
	pagecursor.Params
}

// ListTokensOutput returns one page of token rows (no plaintext).
type ListTokensOutput struct {
	Body struct {
		Tokens []RunnerTokenDTO `json:"tokens"`
		pagecursor.Page
	}
}

// MintTokenInput captures /orgs/{orgId}/runners/{runnerId}/tokens.
type MintTokenInput struct {
	OrgID    string `path:"orgId"`
	RunnerID string `path:"runnerId"`
	Body     struct {
		ExpiresInDays int  `json:"expiresInDays,omitempty" minimum:"1" maximum:"730"`
		RevokeOthers  bool `json:"revokeOthers,omitempty" doc:"revoke the runner's other tokens once this one is stored"`
	}
}

// MintTokenOutput returns the plaintext token *once*.
type MintTokenOutput struct {
	Body struct {
		Token     string         `json:"token"`
		Hash      string         `json:"hash"`
		Hint      string         `json:"hint"`
		ExpiresAt time.Time      `json:"expiresAt"`
		Record    RunnerTokenDTO `json:"record"`
	}
}

// RevokeTokenInput captures /orgs/{orgId}/runners/{runnerId}/tokens/{hash}.
type RevokeTokenInput struct {
	OrgID    string `path:"orgId"`
	RunnerID string `path:"runnerId"`
	Hash     string `path:"hash"`
}

// RevokeTokenOutput is empty (204).
type RevokeTokenOutput struct{}
