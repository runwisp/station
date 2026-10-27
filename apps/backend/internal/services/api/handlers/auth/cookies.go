package authhandlers

import (
	"context"
	"net/http"
	"time"

	"github.com/runwisp/station-backend/internal/platform/config"
)

const sessionCookieMaxAge = int(30 * 24 * time.Hour / time.Second)

// sessionCookie builds a Set-Cookie that carries the session ID. ctx is the
// request's (see RequestContext), which decides Secure under the auto mode.
func sessionCookie(ctx context.Context, cfg config.AuthConfig, sessionID string) http.Cookie {
	return http.Cookie{
		Name:     cfg.CookieName,
		Value:    sessionID,
		Path:     "/",
		Domain:   cfg.CookieDomain,
		MaxAge:   sessionCookieMaxAge,
		HttpOnly: true,
		Secure:   cfg.SecureCookie(requestHTTPS(ctx)),
		SameSite: http.SameSiteLaxMode,
	}
}

// clearedCookie builds a Set-Cookie that expires the session cookie.
func clearedCookie(ctx context.Context, cfg config.AuthConfig) http.Cookie {
	return http.Cookie{
		Name:     cfg.CookieName,
		Value:    "",
		Path:     "/",
		Domain:   cfg.CookieDomain,
		MaxAge:   -1,
		HttpOnly: true,
		Secure:   cfg.SecureCookie(requestHTTPS(ctx)),
		SameSite: http.SameSiteLaxMode,
	}
}
