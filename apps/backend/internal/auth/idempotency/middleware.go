package idempotency

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"

	"github.com/runwisp/station-backend/internal/core"
	applog "github.com/runwisp/station-backend/internal/platform/log"
	"github.com/runwisp/station-backend/internal/platform/memstate"
)

const idempotencyKeyHeader = "Idempotency-Key"

// maxCachedBody caps what we are willing to hold per key. Mutating
// endpoints return small JSON; anything larger is released instead of cached.
const maxCachedBody = 256 << 10

// maxHashedBody caps the request body read to fingerprint it. A larger body
// passes through without idempotency.
const maxHashedBody = 1 << 20

// maxKeyLen bounds a usable Idempotency-Key (UUIDs and ULIDs are far shorter).
const maxKeyLen = 255

var mutatingMethods = map[string]struct{}{
	http.MethodPost:   {},
	http.MethodPut:    {},
	http.MethodPatch:  {},
	http.MethodDelete: {},
}

// Middleware returns HTTP middleware that enforces idempotency for mutating
// requests bearing an Idempotency-Key header. sessionFromCtx must return the
// authenticated session; if it returns ok=false the middleware is a no-op.
//
// Semantics (the Stripe model):
//   - first request reserves the key and executes; concurrent duplicates get
//     409 instead of executing twice;
//   - deterministic outcomes (status < 500) are cached 24h and replayed;
//   - 5xx (and panics) release the reservation so a retry re-executes;
//   - a key replayed against a different method, path or body gets 422.
//
// Keys are scoped to the session (or API token), not the user: two of a
// user's sessions never share a cached response. A replay comes before the
// route's permission check, which is safe because it only hands the same
// session the response it already received; it runs nothing.
//
// Store errors fail open: idempotency is best-effort protection, not an
// availability dependency.
func Middleware(
	store *memstate.IdempotencyStore,
	sessionFromCtx func(context.Context) (core.Session, bool),
) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if _, ok := mutatingMethods[r.Method]; !ok {
				next.ServeHTTP(w, r)
				return
			}
			key := r.Header.Get(idempotencyKeyHeader)
			// A key past maxKeyLen is no client's retry token, only a way to
			// fill the store; the request runs without one.
			if key == "" || len(key) > maxKeyLen {
				next.ServeHTTP(w, r)
				return
			}
			sess, ok := sessionFromCtx(r.Context())
			if !ok {
				next.ServeHTTP(w, r)
				return
			}

			body, err := io.ReadAll(io.LimitReader(r.Body, maxHashedBody+1))
			r.Body = io.NopCloser(io.MultiReader(bytes.NewReader(body), r.Body))
			if err != nil || len(body) > maxHashedBody {
				next.ServeHTTP(w, r)
				return
			}
			sum := sha256.Sum256(body)
			fingerprint := r.Method + " " + r.URL.Path + " " + hex.EncodeToString(sum[:])
			scope := sess.ID

			cached, state, err := store.Begin(r.Context(), scope, key)
			if err != nil {
				applog.FromContext(r.Context()).Warn("idempotency: begin failed", "err", err)
				next.ServeHTTP(w, r)
				return
			}
			switch state {
			case memstate.BeginReplay:
				if cached.Fingerprint != "" && cached.Fingerprint != fingerprint {
					writeProblem(w, http.StatusUnprocessableEntity,
						"Idempotency-Key was already used for a different request")
					return
				}
				for k, v := range cached.Headers {
					w.Header().Set(k, v)
				}
				w.WriteHeader(cached.StatusCode)
				_, _ = w.Write(cached.Body)
				return
			case memstate.BeginInFlight:
				writeProblem(w, http.StatusConflict,
					"a request with this Idempotency-Key is still in flight; retry shortly")
				return
			case memstate.BeginProceed:
			}

			// We hold the reservation. Release it on any path that doesn't
			// cache - including a handler panic - so the client's retry
			// re-executes instead of hitting 409 until the in-flight TTL.
			finished := false
			defer func() {
				if !finished {
					release(r.Context(), store, scope, key)
				}
			}()

			cw := newCapturingWriter(w)
			next.ServeHTTP(cw, r)
			finished = true

			if cw.status >= 500 || cw.body.Len() > maxCachedBody {
				release(r.Context(), store, scope, key)
				return
			}
			resp := memstate.IdempotencyResponse{
				StatusCode:  cw.status,
				Headers:     cw.capturedHeaders(),
				Body:        cw.body.Bytes(),
				Fingerprint: fingerprint,
			}
			if err := store.Finish(r.Context(), scope, key, resp, true); err != nil {
				applog.FromContext(r.Context()).Warn("idempotency: cache failed", "err", err)
			}
		})
	}
}

func release(ctx context.Context, store *memstate.IdempotencyStore, scope, key string) {
	if err := store.Finish(ctx, scope, key, memstate.IdempotencyResponse{}, false); err != nil {
		applog.FromContext(ctx).Warn("idempotency: release failed", "err", err)
	}
}

// writeProblem emits the huma-style application/problem+json error envelope.
func writeProblem(w http.ResponseWriter, status int, detail string) {
	w.Header().Set("Content-Type", "application/problem+json")
	w.WriteHeader(status)
	body, _ := json.Marshal(map[string]any{
		"title":  http.StatusText(status),
		"status": status,
		"detail": detail,
	})
	_, _ = w.Write(body)
}
