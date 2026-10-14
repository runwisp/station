package httpx

import (
	"net/http"

	"github.com/runwisp/station-backend/internal/auth/apikey"
)

// CSRF rejects cross-origin browser requests with unsafe methods, judged by
// Sec-Fetch-Site / Origin (net/http.CrossOriginProtection). The dashboard is
// served from the same origin as the API, so no other origin is trusted.
// Requests carrying an org API token as a Bearer credential skip the check:
// middleware.BearerAuth judges them by the token alone and drops any cookie
// session, so a third-party page can't forge them. Any other Authorization
// value gets the check, since the request may still ride on the session
// cookie. That includes a runner token: no API route authenticates one (the
// daemon WS is mounted ahead of the router), so its cookie session stands.
func CSRF(next http.Handler) http.Handler {
	protected := http.NewCrossOriginProtection().Handler(next)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// The same parse BearerAuth uses: a header it wouldn't take as an API
		// token (malformed, oversized) leaves the cookie session in charge,
		// so it must not skip the check either.
		if _, ok := apikey.FromAuthorization(r.Header.Get("Authorization")); ok {
			next.ServeHTTP(w, r)
			return
		}
		protected.ServeHTTP(w, r)
	})
}
