// Package inviteshandlers exposes POST /api/v1/invites/{lookup,accept} and
// the signed-in user's own invites under /api/v1/me/invites.
package inviteshandlers

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/runwisp/station-backend/internal/auth/middleware"
	"github.com/runwisp/station-backend/internal/services/api/orgmgmt"
)

// Deps is the bundle of collaborators every handler in this package needs.
type Deps struct {
	Service *orgmgmt.Service
}

// LookupOutput describes the invite behind a token.
type LookupOutput struct {
	Body struct {
		OrgName    string    `json:"orgName"`
		Email      string    `json:"email"      doc:"the invited address; only this account can accept"`
		Name       string    `json:"name,omitempty" doc:"the invitee's name as the inviter entered it"`
		InvitedBy  string    `json:"invitedBy,omitempty" doc:"display name of the user who sent the invite; absent when unknown"`
		RoleName   string    `json:"roleName,omitempty" doc:"name of the role the invite grants, comma-separated when several; absent when it grants none"`
		ExpiresAt  time.Time `json:"expiresAt"`
		HasAccount bool      `json:"hasAccount" doc:"an account with this email exists, so the invitee should sign in rather than sign up"`
	}
}

// AcceptInput is the JSON body for POST /api/v1/invites/accept and
// POST /api/v1/invites/lookup.
type AcceptInput struct {
	Body struct {
		Token string `json:"token" minLength:"1"`
	}
}

// AcceptOutput returns the joined org so the dashboard can switch to it.
type AcceptOutput struct {
	Body struct {
		Org struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		} `json:"org"`
	}
}

// Register mounts POST /api/v1/invites/lookup and /api/v1/invites/accept.
func Register(api huma.API, deps Deps) {
	// POST with the token in the body, not GET /invites/{token}, so the token
	// stays out of access logs.
	huma.Register(api, huma.Operation{
		OperationID: "invites-lookup",
		Method:      http.MethodPost,
		Path:        "/api/v1/invites/lookup",
		Summary:     "Look up invite",
		Description: "Describe the invite behind a token without consuming it, so the invitee can see what they're joining before signing in. The token is the credential.",
		Tags:        []string{"invites"},
		Metadata:    map[string]any{middleware.MetaPublic: true},
	}, func(ctx context.Context, in *AcceptInput) (*LookupOutput, error) {
		info, err := deps.Service.LookupInvite(ctx, in.Body.Token)
		switch {
		case errors.Is(err, orgmgmt.ErrInvalidInviteToken):
			return nil, huma.Error400BadRequest("This invite link is invalid or has expired.")
		case err != nil:
			return nil, err
		}
		out := &LookupOutput{}
		out.Body.OrgName = info.OrgName
		out.Body.Email = info.Email
		out.Body.Name = info.Name
		out.Body.InvitedBy = info.InvitedBy
		out.Body.RoleName = info.RoleName
		out.Body.ExpiresAt = info.ExpiresAt
		out.Body.HasAccount = info.HasAccount
		return out, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "invites-accept",
		Method:      http.MethodPost,
		Path:        "/api/v1/invites/accept",
		Summary:     "Accept invite",
		Description: "Consume a single-use invite token, activate the membership, and switch the active org.",
		Tags:        []string{"invites"},
	}, func(ctx context.Context, in *AcceptInput) (*AcceptOutput, error) {
		sess, ok := middleware.SessionFromContext(ctx)
		if !ok {
			return nil, huma.Error401Unauthorized("You are not signed in.")
		}
		org, err := deps.Service.AcceptInvite(ctx, sess, in.Body.Token)
		switch {
		case errors.Is(err, orgmgmt.ErrInvalidInviteToken):
			return nil, huma.Error400BadRequest("This invite link is invalid or has expired.")
		case errors.Is(err, orgmgmt.ErrInviteEmailMismatch):
			return nil, huma.Error403Forbidden("This invite was sent to a different email address than the one you're signed in with.")
		case err != nil:
			return nil, err
		}
		out := &AcceptOutput{}
		out.Body.Org.ID = org.ID
		out.Body.Org.Name = org.Name
		return out, nil
	})

	registerMine(api, deps)
}
