package idempotency

import (
	"bytes"
	"net/http"
)

// allowedHeaders lists the response headers worth caching.
// Set-Cookie is intentionally excluded to prevent credential replay.
var allowedHeaders = map[string]struct{}{
	"Content-Type":   {},
	"X-Request-Id":   {},
	"Content-Length": {},
}

// capturingWriter wraps http.ResponseWriter and records status, selected
// headers, and body for idempotency caching. Writes are proxied to the
// underlying writer simultaneously so the real response is still sent.
type capturingWriter struct {
	http.ResponseWriter
	status int
	body   bytes.Buffer
	wrote  bool
}

func newCapturingWriter(w http.ResponseWriter) *capturingWriter {
	return &capturingWriter{ResponseWriter: w, status: http.StatusOK}
}

func (c *capturingWriter) WriteHeader(code int) {
	if !c.wrote {
		c.status = code
		c.wrote = true
	}
	c.ResponseWriter.WriteHeader(code)
}

func (c *capturingWriter) Write(b []byte) (int, error) {
	if !c.wrote {
		c.wrote = true
	}
	c.body.Write(b)
	return c.ResponseWriter.Write(b)
}

// capturedHeaders returns the allowed subset of response headers. Must be
// called after the handler returns so headers are fully written.
func (c *capturingWriter) capturedHeaders() map[string]string {
	h := make(map[string]string)
	for k, vs := range c.ResponseWriter.Header() {
		if _, ok := allowedHeaders[k]; ok && len(vs) > 0 {
			h[k] = vs[0]
		}
	}
	return h
}
