package authhandlers

import (
	"context"
	"errors"
	"net/http"

	"github.com/danielgtaylor/huma/v2"

	"github.com/runwisp/station-backend/internal/auth/middleware"
	authsvc "github.com/runwisp/station-backend/internal/services/api/auth"
)

// RegisterResetPassword mounts POST /api/v1/auth/reset-password.
func RegisterResetPassword(api huma.API, deps Deps) {
	huma.Register(api, huma.Operation{
		OperationID:   "auth-reset-password",
		Method:        http.MethodPost,
		Path:          "/api/v1/auth/reset-password",
		Summary:       "Reset password",
		Description:   "Consume a single-use reset token, set a new password, and revoke every session for the user.",
		Tags:          []string{"auth"},
		DefaultStatus: http.StatusNoContent,
		Metadata:      map[string]any{middleware.MetaPublic: true},
	}, func(ctx context.Context, in *ResetPasswordInput) (*ResetPasswordOutput, error) {
		err := deps.Service.ResetPassword(ctx, in.Body.Email, in.Body.Token, in.Body.NewPassword)
		switch {
		case errors.Is(err, authsvc.ErrPasswordTooLong):
			// maxLength counts characters; bcrypt's limit is 72 bytes.
			return nil, huma.Error422UnprocessableEntity("Passwords can be at most 72 bytes long.")
		case errors.Is(err, authsvc.ErrInvalidToken):
			return nil, huma.Error400BadRequest("This reset link is invalid or has expired.")
		case err != nil:
			return nil, err
		}
		return &ResetPasswordOutput{}, nil
	})
}
