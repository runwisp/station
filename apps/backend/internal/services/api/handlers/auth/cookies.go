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

// deviceCookie carries the device token that keeps this browser's sign-ins
// apart from strangers' guesses at the same address. Only the sign-in route
// reads it.
func deviceCookie(ctx context.Context, cfg config.AuthConfig, token string) http.Cookie {
	return http.Cookie{
		Name:     "runwisp_device",
		Value:    token,
		Path:     "/api/v1/auth/login",
		Domain:   cfg.CookieDomain,
		MaxAge:   int(365 * 24 * time.Hour / time.Second),
		HttpOnly: true,
		Secure:   cfg.SecureCookie(requestHTTPS(ctx)),
		SameSite: http.SameSiteStrictMode,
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
