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
		Description:   "Consume a single-use verification token and mark the user's email as verified. For an address the account is changing to, the change takes effect.",
		Tags:          []string{"auth"},
		DefaultStatus: http.StatusNoContent,
		Metadata:      middleware.Public(),
	}, func(ctx context.Context, in *VerifyEmailInput) (*VerifyEmailOutput, error) {
		err := deps.Service.VerifyEmail(ctx, in.Body.Email, in.Body.Token)
		switch {
		case errors.Is(err, authsvc.ErrInvalidToken):
			return nil, huma.Error400BadRequest("This verification link is invalid or has expired.")
		case errors.Is(err, authsvc.ErrEmailTaken):
			return nil, huma.Error409Conflict("Another account already uses this email.")
		case err != nil:
			return nil, err
		}
		return &VerifyEmailOutput{}, nil
	})
}
