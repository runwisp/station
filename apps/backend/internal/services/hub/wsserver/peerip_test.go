package wsserver

import (
	"net/http/httptest"
	"testing"
)

// Without a trusted-proxy resolver, a daemon can't plant its audit IP.
func TestPeerIPIgnoresForwardingHeaders(t *testing.T) {
	r := httptest.NewRequest("GET", "/api/v1/runner/ws", nil)
	r.RemoteAddr = "203.0.113.7:51000"
	r.Header.Set("X-Forwarded-For", "10.9.9.9")
	r.Header.Set("X-Real-Ip", "10.8.8.8")
	if got := New(Config{}).clientIP(r); got != "203.0.113.7" {
		t.Fatalf("clientIP = %q, want the peer address", got)
	}
}
