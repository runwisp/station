package authhandlers

import (
	"context"
	"net/http"

	"github.com/danielgtaylor/huma/v2"

	"github.com/runwisp/station-backend/internal/auth/middleware"
)

// RegisterLogout mounts POST /api/v1/auth/logout.
func RegisterLogout(api huma.API, deps Deps) {
	huma.Register(api, huma.Operation{
		OperationID: "auth-logout",
		Method:      http.MethodPost,
		Path:        "/api/v1/auth/logout",
		Summary:     "Sign out",
		Description: "Revoke the current session and clear the session cookie.",
		Tags:        []string{"auth"},
		Metadata:    map[string]any{middleware.MetaPublic: true},
	}, func(ctx context.Context, _ *LogoutInput) (*LogoutOutput, error) {
		out := &LogoutOutput{
			SetCookie: []http.Cookie{clearedCookie(ctx, deps.Cfg)},
		}
		sess, ok := middleware.SessionFromContext(ctx)
		if !ok {
			return out, nil
		}
		if err := deps.Service.Logout(ctx, sess.ID); err != nil {
			return nil, err
		}
		return out, nil
	})
}
