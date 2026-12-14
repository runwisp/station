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

// RegisterLogin mounts POST /api/v1/auth/login.
func RegisterLogin(api huma.API, deps Deps) {
	huma.Register(api, huma.Operation{
		OperationID: "auth-login",
		Method:      http.MethodPost,
		Path:        "/api/v1/auth/login",
		Summary:     "Sign in",
		Description: "Verify credentials and start a session.",
		Tags:        []string{"auth"},
		Metadata:    map[string]any{middleware.MetaPublic: true},
	}, func(ctx context.Context, in *LoginInput) (*LoginOutput, error) {
		ip, ua := remoteContext(ctx)

		res, err := deps.Service.Login(ctx, in.Body.Email, in.Body.Password, ip, ua, in.Device)
		switch {
		case errors.Is(err, password.ErrTooManyAttempts):
			return nil, huma.Error429TooManyRequests("Too many password attempts. Try again in a few minutes.")
		case errors.Is(err, authsvc.ErrInvalidCredentials):
			return nil, huma.Error401Unauthorized("Invalid email or password.")
		case errors.Is(err, authsvc.ErrOIDCNeedsLicense):
			return nil, huma.Error403Forbidden(oidcNeedsLicenseMessage)
		case errors.Is(err, authsvc.ErrPasswordLoginDisabled):
			return nil, huma.Error403Forbidden("Password sign-in is turned off. Use single sign-on.")
		case errors.Is(err, authsvc.ErrEmailNotVerified):
			return nil, huma.Error403Forbidden("Verify your email address first.")
		case err != nil:
			return nil, err
		}

		out := &LoginOutput{}
		out.SetCookie = []http.Cookie{
			sessionCookie(ctx, deps.Cfg, res.SessionID),
			deviceCookie(ctx, deps.Cfg, res.Device),
		}
		out.Body.User = userToDTO(res.User)
		return out, nil
	})
}
