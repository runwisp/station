package metrics

import (
	"bufio"
	"errors"
	"net"
	"net/http"
	"strconv"
	"time"

	"github.com/go-chi/chi/v5"
)

// Instrument returns chi-aware middleware that records every HTTP request
// against r.HTTPRequests + r.HTTPDuration. The route label is the chi
// route pattern (e.g. "/api/v1/orgs/{orgId}/runners"), NOT the raw URL,
// so cardinality stays bounded by the number of registered handlers.
func (r *Registry) Instrument() func(http.Handler) http.Handler {
	if r == nil {
		return func(next http.Handler) http.Handler { return next }
	}
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			start := time.Now()
			rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
			next.ServeHTTP(rec, req)

			route := routePattern(req)
			method := methodLabel(req.Method)
			r.HTTPRequests.WithLabelValues(route, method, strconv.Itoa(rec.status)).Inc()
			r.HTTPDuration.WithLabelValues(route, method).Observe(time.Since(start).Seconds())
		})
	}
}

// methodLabel bounds the method label: Go accepts any token as a method, up
// to the header limit, and each new one would be a series kept forever.
func methodLabel(m string) string {
	switch m {
	case http.MethodGet, http.MethodHead, http.MethodPost, http.MethodPut,
		http.MethodPatch, http.MethodDelete, http.MethodOptions:
		return m
	}
	return "other"
}

// routePattern extracts the chi route pattern after the handler has run.
// Falls back to "unmatched" so we never label-bomb on 404s with the raw URL.
func routePattern(req *http.Request) string {
	rctx := chi.RouteContext(req.Context())
	if rctx == nil {
		return "unmatched"
	}
	pat := rctx.RoutePattern()
	if pat == "" {
		return "unmatched"
	}
	return pat
}

type statusRecorder struct {
	http.ResponseWriter
	status int
	wrote  bool
}

func (s *statusRecorder) WriteHeader(code int) {
	if !s.wrote {
		s.status = code
		s.wrote = true
	}
	s.ResponseWriter.WriteHeader(code)
}

func (s *statusRecorder) Write(p []byte) (int, error) {
	s.wrote = true
	return s.ResponseWriter.Write(p)
}

// Flush, Hijack, and Push pass through so SSE / WS upgrades still work.
func (s *statusRecorder) Flush() {
	if f, ok := s.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func (s *statusRecorder) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	if h, ok := s.ResponseWriter.(http.Hijacker); ok {
		return h.Hijack()
	}
	return nil, nil, errors.New("metrics: ResponseWriter does not support Hijack")
}

func (s *statusRecorder) Push(target string, opts *http.PushOptions) error {
	if p, ok := s.ResponseWriter.(http.Pusher); ok {
		return p.Push(target, opts)
	}
	return http.ErrNotSupported
}

// Unwrap exposes the wrapped writer so http.ResponseController can descend to
// the real connection: required for the SSE handler to clear the server's
// WriteTimeout on its long-lived stream.
func (s *statusRecorder) Unwrap() http.ResponseWriter { return s.ResponseWriter }
