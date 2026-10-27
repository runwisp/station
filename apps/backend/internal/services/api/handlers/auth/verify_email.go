package authhandlers

import (
	"context"
	"errors"
	"net/http"

	"github.com/danielgtaylor/huma/v2"

	"github.com/runwisp/station-backend/internal/auth/middleware"
	authsvc "github.com/runwisp/station-backend/internal/services/api/auth"
)

// RegisterVerifyEmail mounts POST /api/v1/auth/verify-email.
func RegisterVerifyEmail(api huma.API, deps Deps) {
	huma.Register(api, huma.Operation{
		OperationID:   "auth-verify-email",
		Method:        http.MethodPost,
		Path:          "/api/v1/auth/verify-email",
		Summary:       "Verify email",
		Description:   "Consume a single-use verification token and mark the user's email as verified.",
		Tags:          []string{"auth"},
		DefaultStatus: http.StatusNoContent,
		Metadata:      map[string]any{middleware.MetaPublic: true},
	}, func(ctx context.Context, in *VerifyEmailInput) (*VerifyEmailOutput, error) {
		err := deps.Service.VerifyEmail(ctx, in.Body.Email, in.Body.Token)
		switch {
		case errors.Is(err, authsvc.ErrInvalidToken):
			return nil, huma.Error400BadRequest("This verification link is invalid or has expired.")
		case err != nil:
			return nil, err
		}
		return &VerifyEmailOutput{}, nil
	})
}
