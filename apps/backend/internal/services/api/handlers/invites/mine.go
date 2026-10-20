package inviteshandlers

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/runwisp/station-backend/internal/auth/middleware"
	"github.com/runwisp/station-backend/internal/platform/pagecursor"
	"github.com/runwisp/station-backend/internal/services/api/orgmgmt"
)

// MyInviteDTO is a pending invite addressed to the signed-in user.
type MyInviteDTO struct {
	ID        string    `json:"id"`
	OrgID     string    `json:"orgId"`
	OrgName   string    `json:"orgName"`
	ExpiresAt time.Time `json:"expiresAt"`
}

// ListMineOutput is the response for GET /api/v1/me/invites.
type ListMineOutput struct {
	Body struct {
		Invites []MyInviteDTO `json:"invites"`
		pagecursor.Page
	}
}

// ListMineInput selects one page of the caller's invites, in id order.
type ListMineInput struct {
	pagecursor.Params
}

// myInviteListSort names the one order the caller's invites page in.
const myInviteListSort = "id"

// MineInput addresses one of the caller's pending invites.
type MineInput struct {
	InviteID string `path:"inviteId"`
}

// registerMine mounts the signed-in user's own invites: the dashboard lists
// them on onboarding so an invitee can join without the emailed link.
func registerMine(api huma.API, deps Deps) {
	huma.Register(api, huma.Operation{
		OperationID: "me-invites-list",
		Method:      http.MethodGet,
		Path:        "/api/v1/me/invites",
		Summary:     "List my invites",
		Description: "Pending, unexpired invites addressed to the signed-in user's email.",
		Tags:        []string{"invites"},
	}, func(ctx context.Context, in *ListMineInput) (*ListMineOutput, error) {
		sess, ok := middleware.SessionFromContext(ctx)
		if !ok {
			return nil, huma.Error401Unauthorized("You are not signed in.")
		}
		var after string
		if in.After != "" {
			if err := pagecursor.Decode(in.After, myInviteListSort, &after); err != nil {
				return nil, huma.Error400BadRequest("invalid cursor")
			}
		}
		invites, more, total, err := deps.Service.ListMyInvites(ctx, sess, after, in.Limit)
		if err != nil {
			return nil, err
		}
		out := &ListMineOutput{}
		out.Body.Invites = []MyInviteDTO{}
		for _, i := range invites {
			out.Body.Invites = append(out.Body.Invites, MyInviteDTO{ID: i.ID, OrgID: i.OrgID, OrgName: i.OrgName, ExpiresAt: i.ExpiresAt})
		}
		if more {
			out.Body.NextCursor = pagecursor.Encode(myInviteListSort, invites[len(invites)-1].ID)
		}
		if total != nil {
			out.Body.SetTotal(*total)
		}
		return out, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "me-invites-accept",
		Method:      http.MethodPost,
		Path:        "/api/v1/me/invites/{inviteId}/accept",
		Summary:     "Accept my invite",
		Description: "Activate a pending invite addressed to the signed-in user and switch the active org to it.",
		Tags:        []string{"invites"},
	}, func(ctx context.Context, in *MineInput) (*AcceptOutput, error) {
		sess, ok := middleware.SessionFromContext(ctx)
		if !ok {
			return nil, huma.Error401Unauthorized("You are not signed in.")
		}
		org, err := deps.Service.AcceptMyInvite(ctx, sess, in.InviteID)
		if errors.Is(err, orgmgmt.ErrInvalidInviteToken) {
			return nil, huma.Error404NotFound("This invite doesn't exist or has expired.")
		} else if err != nil {
			return nil, err
		}
		out := &AcceptOutput{}
		out.Body.Org.ID = org.ID
		out.Body.Org.Name = org.Name
		return out, nil
	})

	huma.Register(api, huma.Operation{
		OperationID:   "me-invites-decline",
		Method:        http.MethodDelete,
		Path:          "/api/v1/me/invites/{inviteId}",
		Summary:       "Decline my invite",
		Tags:          []string{"invites"},
		DefaultStatus: http.StatusNoContent,
	}, func(ctx context.Context, in *MineInput) (*struct{}, error) {
		sess, ok := middleware.SessionFromContext(ctx)
		if !ok {
			return nil, huma.Error401Unauthorized("You are not signed in.")
		}
		err := deps.Service.DeclineMyInvite(ctx, sess, in.InviteID)
		if errors.Is(err, orgmgmt.ErrInvalidInviteToken) {
			return nil, huma.Error404NotFound("This invite doesn't exist or has expired.")
		}
		return nil, err
	})
}
