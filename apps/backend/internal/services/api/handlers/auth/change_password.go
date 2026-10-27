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

// ChangePasswordInput is the JSON body for POST /api/v1/me/password.
type ChangePasswordInput struct {
	Body struct {
		CurrentPassword string `json:"currentPassword" minLength:"1"`
		NewPassword     string `json:"newPassword"     minLength:"8" maxLength:"72"`
	}
}

// ChangePasswordOutput carries the replacement session cookie.
type ChangePasswordOutput struct {
	SetCookie []http.Cookie `header:"Set-Cookie"`
}

// RegisterChangePassword mounts POST /api/v1/me/password.
func RegisterChangePassword(api huma.API, deps Deps) {
	huma.Register(api, huma.Operation{
		OperationID:   "me-change-password",
		Method:        http.MethodPost,
		Path:          "/api/v1/me/password",
		Summary:       "Change password",
		Description:   "Replace the authenticated user's password. Signs out every other session.",
		Tags:          []string{"me"},
		DefaultStatus: http.StatusNoContent,
	}, func(ctx context.Context, in *ChangePasswordInput) (*ChangePasswordOutput, error) {
		sess, err := middleware.RequireSession(ctx)
		if err != nil {
			return nil, err
		}
		sid, err := deps.Service.ChangePassword(ctx, sess, in.Body.CurrentPassword, in.Body.NewPassword)
		switch {
		case errors.Is(err, authsvc.ErrPasswordTooLong):
			// maxLength counts characters; bcrypt's limit is 72 bytes.
			return nil, huma.Error422UnprocessableEntity("Passwords can be at most 72 bytes long.")
		case errors.Is(err, password.ErrTooManyAttempts):
			return nil, huma.Error429TooManyRequests("Too many password attempts. Try again in a few minutes.")
		case errors.Is(err, authsvc.ErrInvalidCredentials):
			// Not 403: the dash treats 403 as a missing permission.
			return nil, huma.Error422UnprocessableEntity("Your current password is incorrect.")
		case err != nil:
			return nil, err
		}
		return &ChangePasswordOutput{SetCookie: []http.Cookie{sessionCookie(ctx, deps.Cfg, sid)}}, nil
	})
}
