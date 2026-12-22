package httpx

import (
	"log/slog"
	"net/http"
	"strings"
	"time"

	applog "github.com/runwisp/station-backend/internal/platform/log"
)

// AccessLog logs one entry per request: method/path/status/bytes/duration_ms
// plus the request id propagated by RequestID. Health probes log at Debug: a
// container healthcheck hits /healthz every few seconds.
func AccessLog(logger *slog.Logger) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			rw := &responseRecorder{ResponseWriter: w, status: http.StatusOK}
			start := time.Now()
			next.ServeHTTP(rw, r)
			level := slog.LevelInfo
			if r.URL.Path == "/healthz" || r.URL.Path == "/readyz" {
				level = slog.LevelDebug
			}
			logger.Log(r.Context(), level, "http request",
				"method", r.Method,
				"path", loggedPath(r.URL.Path),
				"status", rw.status,
				"bytes", rw.bytes,
				"durationMs", time.Since(start).Milliseconds(),
				"requestId", applog.RequestID(r.Context()),
			)
		})
	}
}

// loggedPath is path as the access log records it. The dashboard's invite
// page carries the invite token in its path (/invite/{token}), and a token in
// the logs would let anyone reading them accept the invite. A ping URL
// (/ping/{key}/{name}) carries the org's ping key.
func loggedPath(path string) string {
	if strings.HasPrefix(path, "/invite/") {
		return "/invite/[redacted]"
	}
	if rest, ok := strings.CutPrefix(path, "/ping/"); ok {
		_, name, _ := strings.Cut(rest, "/")
		return "/ping/[redacted]/" + name
	}
	return path
}

type responseRecorder struct {
	http.ResponseWriter
	status int
	bytes  int64
	wrote  bool
}

func (r *responseRecorder) WriteHeader(code int) {
	if !r.wrote {
		r.status = code
		r.wrote = true
	}
	r.ResponseWriter.WriteHeader(code)
}

func (r *responseRecorder) Write(b []byte) (int, error) {
	if !r.wrote {
		r.wrote = true
	}
	n, err := r.ResponseWriter.Write(b)
	r.bytes += int64(n)
	return n, err
}

// Flush passes through to the wrapped writer when supported (needed for SSE).
func (r *responseRecorder) Flush() {
	if f, ok := r.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

// Unwrap exposes the wrapped writer so http.ResponseController can descend to
// the real connection. Without it, the SSE handler's
// SetWriteDeadline(time.Time{}) (clearing the server's 30s WriteTimeout for a
// long-lived stream) silently no-ops and every stream dies at ~30s.
func (r *responseRecorder) Unwrap() http.ResponseWriter { return r.ResponseWriter }
