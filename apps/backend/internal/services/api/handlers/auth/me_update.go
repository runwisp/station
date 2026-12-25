package authhandlers

import (
	"context"
	"errors"
	"net/http"

	"github.com/danielgtaylor/huma/v2"

	"github.com/runwisp/station-backend/internal/auth/middleware"
	"github.com/runwisp/station-backend/internal/auth/password"
	authsvc "github.com/runwisp/station-backend/internal/services/api/auth"
)

// UpdateMeInput is the JSON body for PATCH /api/v1/me.
type UpdateMeInput struct {
	Body struct {
		Name            string `json:"name"                      minLength:"1" pattern:"\\S" doc:"Display name"`
		Email           string `json:"email"                     format:"email"              doc:"Email address (the pending one, to leave a pending change as it is); changing it requires currentPassword, or a sign-in within the last 10 minutes for an account without a password"`
		Gravatar        bool   `json:"gravatar"                                              doc:"Use the Gravatar for email as the avatar"`
		CurrentPassword string `json:"currentPassword,omitempty"                             doc:"Current password, required when the email changes (ignored for an account without one)"`
	}
}

// UpdateMeOutput returns the updated user.
type UpdateMeOutput struct {
	Body struct {
		User UserDTO `json:"user"`
	}
}

// RegisterUpdateMe mounts PATCH /api/v1/me.
func RegisterUpdateMe(api huma.API, deps Deps) {
	huma.Register(api, huma.Operation{
		OperationID: "me-update",
		Method:      http.MethodPatch,
		Path:        "/api/v1/me",
		Summary:     "Update profile",
		Description: "Update the authenticated user's name, email and avatar. An email change needs the current password (an account without one: a sign-in within the last 10 minutes) and, when verification is required, takes effect once the link mailed to the new address is opened; until then it is pendingEmail. Sending the current email cancels a pending change.",
		Tags:        []string{"me"},
	}, func(ctx context.Context, in *UpdateMeInput) (*UpdateMeOutput, error) {
		sess, err := middleware.RequireSession(ctx)
		if err != nil {
			return nil, err
		}

		user, err := deps.Service.UpdateProfile(ctx, sess, in.Body.Name, in.Body.Email, in.Body.Gravatar, in.Body.CurrentPassword)
		switch {
		case errors.Is(err, password.ErrTooManyAttempts):
			return nil, huma.Error429TooManyRequests("Too many password attempts. Try again in a few minutes.")
		case errors.Is(err, authsvc.ErrInvalidCredentials):
			// Not 403: the dash treats 403 as a missing permission.
			return nil, huma.Error422UnprocessableEntity("Your current password is incorrect.")
		case errors.Is(err, authsvc.ErrSignInTooOld):
			return nil, huma.Error422UnprocessableEntity("Sign in again, then change your email within 10 minutes.")
		case errors.Is(err, authsvc.ErrEmailTaken):
			return nil, huma.Error409Conflict("Another account already uses this email.")
		case errors.Is(err, authsvc.ErrEmailDeliveryFailed):
			return nil, huma.Error502BadGateway("Nothing was saved: the verification email couldn't be sent. Check the station's SMTP settings.")
		case err != nil:
			return nil, err
		}

		out := &UpdateMeOutput{}
		out.Body.User = userToDTO(user)
		return out, nil
	})
}
