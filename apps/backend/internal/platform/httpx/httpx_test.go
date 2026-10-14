package httpx

import (
	"bytes"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	applog "github.com/runwisp/station-backend/internal/platform/log"
)

func TestRequestIDMintsAndPropagates(t *testing.T) {
	var seenID string
	h := RequestID(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seenID = applog.RequestID(r.Context())
		w.WriteHeader(http.StatusOK)
	}))
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if seenID == "" {
		t.Fatal("no request id in ctx")
	}
	if rec.Header().Get("X-Request-Id") != seenID {
		t.Errorf("response header mismatch: %q vs %q", rec.Header().Get("X-Request-Id"), seenID)
	}
}

func TestRequestIDPreservesIncoming(t *testing.T) {
	var seenID string
	h := RequestID(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seenID = applog.RequestID(r.Context())
	}))
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set("X-Request-Id", "client-supplied")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if seenID != "client-supplied" {
		t.Errorf("seen=%q", seenID)
	}
	if rec.Header().Get("X-Request-Id") != "client-supplied" {
		t.Errorf("response echoes %q", rec.Header().Get("X-Request-Id"))
	}
}

func TestRecovererTurnsPanicInto500(t *testing.T) {
	var buf bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelError}))
	h := Recoverer(logger)(http.HandlerFunc(func(_ http.ResponseWriter, _ *http.Request) {
		panic("boom")
	}))
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusInternalServerError {
		t.Errorf("status=%d want 500", rec.Code)
	}
	if !strings.Contains(buf.String(), "boom") {
		t.Errorf("log missing panic value: %s", buf.String())
	}
}

func TestAccessLogCapturesStatusBytes(t *testing.T) {
	var buf bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&buf, &slog.HandlerOptions{Level: slog.LevelInfo}))
	h := AccessLog(logger)(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusTeapot)
		_, _ = io.WriteString(w, "hello")
	}))
	req := httptest.NewRequest(http.MethodGet, "/x", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	out := buf.String()
	if !strings.Contains(out, `"status":418`) {
		t.Errorf("missing status: %s", out)
	}
	if !strings.Contains(out, `"bytes":5`) {
		t.Errorf("missing bytes: %s", out)
	}
}

// The SSE handler clears the server's WriteTimeout via http.ResponseController,
// which must be able to descend through every middleware wrapper to the real
// connection. A wrapper without Unwrap() makes SetWriteDeadline silently fail
// and every SSE stream gets cut at WriteTimeout (~30s) with a clean EOF.
func TestAccessLogPreservesResponseController(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	var ctlErr error
	h := AccessLog(logger)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctlErr = http.NewResponseController(w).SetWriteDeadline(time.Time{})
	}))
	srv := httptest.NewServer(h)
	defer srv.Close()
	resp, err := http.Get(srv.URL)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	_ = resp.Body.Close()
	if ctlErr != nil {
		t.Fatalf("SetWriteDeadline through the AccessLog wrapper: %v", ctlErr)
	}
}

func TestCSRFRejectsCrossSiteBrowserPost(t *testing.T) {
	h := CSRF(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	cases := []struct {
		name   string
		method string
		header map[string]string
		want   int
	}{
		{"cross-site post", http.MethodPost, map[string]string{"Sec-Fetch-Site": "cross-site"}, http.StatusForbidden},
		{"foreign origin", http.MethodPost, map[string]string{"Origin": "https://evil.example"}, http.StatusForbidden},
		{"same-origin post", http.MethodPost, map[string]string{"Sec-Fetch-Site": "same-origin"}, http.StatusOK},
		{"cross-site get", http.MethodGet, map[string]string{"Sec-Fetch-Site": "cross-site"}, http.StatusOK},
		{"non-browser", http.MethodPost, nil, http.StatusOK},
		{"api token", http.MethodPost, map[string]string{"Sec-Fetch-Site": "cross-site", "Authorization": "Bearer rwapi_x"}, http.StatusOK},
		{"runner token rides on the cookie", http.MethodPost, map[string]string{"Sec-Fetch-Site": "cross-site", "Authorization": "bearer rwrun_x"}, http.StatusForbidden},
		{"unknown bearer", http.MethodPost, map[string]string{"Sec-Fetch-Site": "cross-site", "Authorization": "Bearer x"}, http.StatusForbidden},
		{"basic auth", http.MethodPost, map[string]string{"Sec-Fetch-Site": "cross-site", "Authorization": "Basic eDp5"}, http.StatusForbidden},
	}
	for _, tc := range cases {
		req := httptest.NewRequest(tc.method, "http://station.example/api/v1/x", nil)
		for k, v := range tc.header {
			req.Header.Set(k, v)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != tc.want {
			t.Errorf("%s: status = %d, want %d", tc.name, rec.Code, tc.want)
		}
	}
}
