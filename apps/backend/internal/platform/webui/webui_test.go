package webui

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

// The committed tree holds only .gitkeep (no real build), so Handler must serve
// the "not bundled" hint rather than pretend a dashboard exists.
func TestHandler_NotBundled(t *testing.T) {
	if Bundled() {
		t.Skip("a real dashboard build is staged in dist/; not-bundled path untestable here")
	}
	rec := httptest.NewRecorder()
	Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("want 503 hint, got %d", rec.Code)
	}
}

// Regardless of whether a build is staged, /api/* must never resolve to the SPA
// shell or the not-bundled hint: that path belongs to the API router and a
// miss is a real 404.
func TestHandler_APIPathNeverSPA(t *testing.T) {
	rec := httptest.NewRecorder()
	Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/nope", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("want 404 for /api miss, got %d", rec.Code)
	}
}

// The dashboard only serves reads; a write to a non-API path is refused, not
// answered with the SPA shell.
func TestHandler_WriteToUIPathRefused(t *testing.T) {
	rec := httptest.NewRecorder()
	Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/tasks", nil))
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("want 405 for POST /tasks, got %d", rec.Code)
	}
}

// HSTS goes only on responses to HTTPS requests: over plain HTTP the browser
// ignores it, and a station without TLS must stay reachable.
func TestSecurityHeaders_HSTSOnlyOverHTTPS(t *testing.T) {
	ok := http.HandlerFunc(func(http.ResponseWriter, *http.Request) {})
	for https, want := range map[bool]string{true: "max-age=31536000", false: ""} {
		rec := httptest.NewRecorder()
		SecurityHeaders(ok, func(*http.Request) bool { return https }).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
		if got := rec.Header().Get("Strict-Transport-Security"); got != want {
			t.Errorf("https=%v: HSTS = %q, want %q", https, got, want)
		}
	}
}
