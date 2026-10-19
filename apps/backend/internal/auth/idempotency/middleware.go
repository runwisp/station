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

