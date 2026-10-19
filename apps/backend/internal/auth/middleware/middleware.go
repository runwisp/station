package middleware

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"

	"github.com/danielgtaylor/huma/v2"

	"github.com/runwisp/station-backend/internal/auth/apikey"
	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/platform/config"
)

type ctxKey int

const sessionKey ctxKey = iota

// SessionFromContext returns the session injected by Auth, and whether one
// was found. Exported so other packages (e.g. idempotency) can read it.
func SessionFromContext(ctx context.Context) (core.Session, bool) {
	s, ok := ctx.Value(sessionKey).(core.Session)
	return s, ok
}

// RequireSession is SessionFromContext for huma handlers: a missing session
// becomes a 401.
func RequireSession(ctx context.Context) (core.Session, error) {
	s, ok := SessionFromContext(ctx)
	if !ok {
		return core.Session{}, huma.Error401Unauthorized("You are not signed in.")
	}
	return s, nil
}

// WithSession returns ctx carrying s, as Auth leaves it for a signed-in request.
func WithSession(ctx context.Context, s core.Session) context.Context {
	return context.WithValue(ctx, sessionKey, s)
}

// BearerAuth authenticates `Authorization: Bearer rwapi_...` org API tokens.
// Mount it after Auth: a request carrying an API token is judged by the token
// alone (a cookie session on the same request is discarded, so the two can
// never mix), and an invalid token leaves the request unauthenticated. Other
// Authorization values (runner tokens) pass through untouched. Bearer requests
// never rely on cookies, so there is no cookie/CSRF surface to guard.
func BearerAuth(tokens core.APITokenAuthenticator) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			tok, ok := apikey.FromAuthorization(r.Header.Get("Authorization"))
			if !ok {
				next.ServeHTTP(w, r)
				return
			}
			ctx := context.WithValue(r.Context(), sessionKey, nil) // drop any cookie session
			sess, ok, err := tokens.AuthenticateAPIToken(ctx, tok)
			switch {
			case errors.Is(err, core.ErrAPITokenPaused):
				// Say why, or the caller can't tell a paused token from a
				// revoked one.
				w.Header().Set("Content-Type", "application/problem+json")
				w.WriteHeader(http.StatusUnauthorized)
				_ = json.NewEncoder(w).Encode(map[string]any{
					"title": "Unauthorized", "status": http.StatusUnauthorized, "detail": err.Error(),
				})
				return
			case err == nil && ok:
				ctx = WithSession(ctx, sess)
			}
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}

// Auth reads the session cookie, calls store.Lookup, and injects the Session
// into the request context. Unauthenticated requests are passed through
// unchanged: the Permissions middleware gates protected operations.
func Auth(store core.SessionStore, cfg config.AuthConfig) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			cookie, err := r.Cookie(cfg.CookieName)
			if err != nil {
				next.ServeHTTP(w, r)
				return
			}
			sess, ok, err := store.Lookup(r.Context(), cookie.Value)
			if err != nil || !ok {
				next.ServeHTTP(w, r)
				return
			}
			next.ServeHTTP(w, r.WithContext(WithSession(r.Context(), sess)))
		})
	}
}

// WithoutSession returns ctx with no session in it, as before Auth ran.
func WithoutSession(ctx context.Context) context.Context {
	return context.WithValue(ctx, sessionKey, nil)
}

// Revalidate drops the session Auth found when check refuses it, leaving the
// request unauthenticated. check sees every session and decides whether one
// is due (sessions started by single sign-on carry a revalidation time).
// Mount it right after Auth.
func Revalidate(check func(context.Context, core.Session) bool) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			sess, ok := SessionFromContext(r.Context())
			if ok && !check(r.Context(), sess) {
				r = r.WithContext(context.WithValue(r.Context(), sessionKey, nil))
			}
			next.ServeHTTP(w, r)
		})
	}
}
