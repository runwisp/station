package httpx

import (
	"net/http"

	applog "github.com/runwisp/station-backend/internal/platform/log"
)

const requestIDHeader = "X-Request-Id"

// RequestID copies (or mints) a request id, stores it on ctx, and echoes it
// back on the response. Place at the top of the middleware chain.
func RequestID(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := r.Header.Get(requestIDHeader)
		if id == "" {
			id = applog.NewRequestID()
		}
		w.Header().Set(requestIDHeader, id)
		ctx := applog.WithRequestID(r.Context(), id)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}
