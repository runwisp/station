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

// DeleteAccountInput is the JSON body for POST /api/v1/me/delete.
type DeleteAccountInput struct {
	Body struct {
		// Password is the user's password; a user without one (single
		// sign-on) leaves it out and must have signed in recently instead.
		Password string `json:"password,omitempty" required:"false"`
	}
}

func registerDeleteAccount(api huma.API, deps Deps) {
	huma.Register(api, huma.Operation{
		OperationID: "me-delete",
		Method:      http.MethodPost,
		Path:        "/api/v1/me/delete",
		Summary:     "Delete my account",
		Description: "Delete the signed-in user after checking their password (for a user without one, that they " +
			"signed in within the last 10 minutes): their memberships, API tokens and sessions, " +
			"and every organization where they are the only member. Refused while they are the last owner of an " +
			"organization that has other members, and for the station's operator while other accounts exist.",
		Tags:          []string{"me"},
		DefaultStatus: http.StatusNoContent,
	}, func(ctx context.Context, in *DeleteAccountInput) (*struct{}, error) {
		sess, ok := middleware.SessionFromContext(ctx)
		if !ok {
			return nil, huma.Error401Unauthorized("You are not signed in.")
		}
		if sess.APIToken {
			return nil, huma.Error403Forbidden("An API token can't delete an account.")
		}
		err := deps.Service.DeleteAccount(ctx, sess, in.Body.Password)
		var lastOwner *orgmgmt.LastOwnerError
		switch {
		case errors.Is(err, password.ErrTooManyAttempts):
			return nil, huma.Error429TooManyRequests("Too many password attempts. Try again in a few minutes.")
		case errors.Is(err, orgmgmt.ErrWrongPassword):
			// Not 403: the dash treats 403 as a missing permission.
			return nil, huma.Error422UnprocessableEntity("Incorrect password.")
		case errors.Is(err, orgmgmt.ErrSignInTooOld):
			return nil, huma.Error422UnprocessableEntity("Sign in again, then delete your account within 10 minutes.")
		case errors.Is(err, orgmgmt.ErrOperator):
			return nil, huma.Error409Conflict("You're the station's operator. Run 'station set-operator' to hand that over first.")
		case errors.As(err, &lastOwner):
			return nil, huma.Error409Conflict("You're the last owner of " + lastOwner.OrgName +
				", which has other members. Make someone else an owner or delete it first.")
		default:
			return nil, err
		}
	})
}

// DeleteBlockerDTO is an org named by the account delete check.
type DeleteBlockerDTO struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// DeleteBlockersOutput is the response of GET /api/v1/me/delete.
type DeleteBlockersOutput struct {
	Body struct {
		Orgs    []DeleteBlockerDTO `json:"orgs" doc:"Orgs where the caller is the last owner and others are members; the delete is refused while any remain"`
		Deleted []DeleteBlockerDTO `json:"deleted" doc:"Orgs where the caller is the only member; deleting the account deletes them too"`
		// Operator blocks the delete like Orgs does.
		Operator bool `json:"operator" doc:"The caller is the station's operator and other accounts exist; the delete is refused until the role is handed over"`
	}
}

func registerDeleteBlockers(api huma.API, deps Deps) {
	huma.Register(api, huma.Operation{
		OperationID: "me-delete-blockers",
		Method:      http.MethodGet,
		Path:        "/api/v1/me/delete",
		Summary:     "Check whether I can delete my account",
		Description: "The organizations that refuse deleting the signed-in user (those where they are the last owner and others are members), " +
			"and those the delete takes with it (those where they are the only member).",
		Tags: []string{"me"},
	}, func(ctx context.Context, _ *struct{}) (*DeleteBlockersOutput, error) {
		sess, ok := middleware.SessionFromContext(ctx)
		if !ok {
			return nil, huma.Error401Unauthorized("You are not signed in.")
		}
		blockers, deleted, err := deps.Service.AccountDeleteImpact(ctx, sess.UserID)
		if err != nil {
			return nil, err
		}
		operator, err := deps.Service.OperatorNeeded(ctx, sess.UserID)
		if err != nil {
			return nil, err
		}
		out := &DeleteBlockersOutput{}
		out.Body.Operator = operator
		out.Body.Orgs = []DeleteBlockerDTO{}
		out.Body.Deleted = []DeleteBlockerDTO{}
		for _, b := range blockers {
			out.Body.Orgs = append(out.Body.Orgs, DeleteBlockerDTO{ID: b.OrgID, Name: b.OrgName})
		}
		for _, o := range deleted {
			out.Body.Deleted = append(out.Body.Deleted, DeleteBlockerDTO{ID: o.ID, Name: o.Name})
		}
		return out, nil
	})
}
