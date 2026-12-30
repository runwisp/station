package authhandlers

import (
	"context"
	"net/http"
	"strings"

	"github.com/runwisp/station-backend/internal/platform/dashurl"
	"github.com/runwisp/station-backend/internal/platform/httpx"
)

type uaKey struct{}

// RequestContext is HTTP middleware that captures the client IP (resolved by
// the router's trusted-proxy-aware func), the User-Agent header and the
// public origin the client reached (origin, likewise proxy-aware, as
// "scheme://host") into the request context. Handlers read the first two via
// remoteContext to record session metadata, and the origin via requestHTTPS
// for the cookie's Secure flag and via requestOrigin for the single sign-on
// callback URL. The auth service reads it too, to learn the dashboard URL
// from an owner's sign-in (dashurl.URL.Learn), and the audit log the client
// IP (httpx.ClientIP).
func RequestContext(clientIP, origin, untrustedProxy func(*http.Request) string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ctx := httpx.WithClientIP(r.Context(), clientIP(r))
			ctx = context.WithValue(ctx, uaKey{}, strings.ToValidUTF8(r.UserAgent(), "\uFFFD"))
			ctx = dashurl.WithRequestOrigin(ctx, origin(r))
			ctx = context.WithValue(ctx, untrustedProxyKey{}, untrustedProxy(r))
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}

type untrustedProxyKey struct{}

// untrustedProxy reports the proxy RequestContext saw this request come
// through without trusting it (httpx.UntrustedProxy); "" when none.
func untrustedProxy(ctx context.Context) string {
	v, _ := ctx.Value(untrustedProxyKey{}).(string)
	return v
}

// requestOrigin reports what RequestContext recorded; "" when absent.
func requestOrigin(ctx context.Context) string {
	return dashurl.RequestOrigin(ctx)
}

// requestHTTPS reports whether the recorded origin is https; false when absent.
func requestHTTPS(ctx context.Context) bool {
	return strings.HasPrefix(requestOrigin(ctx), "https://")
}

func remoteContext(ctx context.Context) (ip, ua string) {
	ua, _ = ctx.Value(uaKey{}).(string)
	return httpx.ClientIP(ctx), ua
}
