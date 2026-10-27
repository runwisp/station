package authhandlers

import (
	"context"
	"net/http"

	"github.com/danielgtaylor/huma/v2"

	"github.com/runwisp/station-backend/internal/auth/middleware"
)

// RegisterForgotPassword mounts POST /api/v1/auth/forgot-password.
func RegisterForgotPassword(api huma.API, deps Deps) {
	huma.Register(api, huma.Operation{
		OperationID:   "auth-forgot-password",
		Method:        http.MethodPost,
		Path:          "/api/v1/auth/forgot-password",
		Summary:       "Request password reset",
		Description:   "Always returns 204 and never reveals whether the email is registered.",
		Tags:          []string{"auth"},
		DefaultStatus: http.StatusNoContent,
		Metadata:      map[string]any{middleware.MetaPublic: true},
	}, func(ctx context.Context, in *ForgotPasswordInput) (*ForgotPasswordOutput, error) {
		if err := deps.Service.ForgotPassword(ctx, in.Body.Email); err != nil {
			return nil, err
		}
		return &ForgotPasswordOutput{}, nil
	})
}

// RegisterResendVerification mounts POST /api/v1/auth/resend-verification.
func RegisterResendVerification(api huma.API, deps Deps) {
	huma.Register(api, huma.Operation{
		OperationID:   "auth-resend-verification",
		Method:        http.MethodPost,
		Path:          "/api/v1/auth/resend-verification",
		Summary:       "Resend verification email",
		Description:   "Always returns 204 and never reveals whether the email is registered or verified.",
		Tags:          []string{"auth"},
		DefaultStatus: http.StatusNoContent,
		Metadata:      map[string]any{middleware.MetaPublic: true},
	}, func(ctx context.Context, in *ForgotPasswordInput) (*ForgotPasswordOutput, error) {
		if err := deps.Service.ResendVerification(ctx, in.Body.Email); err != nil {
			return nil, err
		}
		return &ForgotPasswordOutput{}, nil
	})
}
