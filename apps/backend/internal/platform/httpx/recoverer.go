package httpx

import (
	"log/slog"
	"net/http"
	"runtime/debug"

	applog "github.com/runwisp/station-backend/internal/platform/log"
)

// Recoverer turns panics into 500 responses and logs the panic + stack with
// the current request id (if any).
func Recoverer(logger *slog.Logger) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			defer func() {
				if v := recover(); v != nil {
					l := logger
					if id := applog.RequestID(r.Context()); id != "" {
						l = l.With("requestId", id)
					}
					l.Error("http panic",
						"panic", v,
						"stack", string(debug.Stack()),
						"method", r.Method,
						"path", loggedPath(r.URL.Path),
					)
					w.WriteHeader(http.StatusInternalServerError)
				}
			}()
			next.ServeHTTP(w, r)
		})
	}
}
