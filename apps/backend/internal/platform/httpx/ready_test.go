package httpx

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func readyReq(checks map[string]ReadyCheck) *httptest.ResponseRecorder {
	h := ReadyHandler(2*time.Second, checks)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/readyz", nil))
	return rec
}

// An empty Addr must disable the ops listener, not bind :80 (http.Server's
// default).
func TestStartOpsServerEmptyAddrDisabled(t *testing.T) {
	srv, errCh := StartOpsServer(OpsServerConfig{}, nil)
	if srv != nil || errCh != nil {
		t.Fatalf("StartOpsServer(Addr=\"\") = (%v, %v), want (nil, nil)", srv, errCh)
	}
}

func TestReadyHandlerAllPass(t *testing.T) {
	ok := func(context.Context) error { return nil }
	rec := readyReq(map[string]ReadyCheck{"state": ok, "bus": ok})
	if rec.Code != http.StatusOK {
		t.Fatalf("code=%d want 200", rec.Code)
	}
	var body struct {
		Status     string            `json:"status"`
		Components map[string]string `json:"components"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &body)
	if body.Status != "ready" || body.Components["state"] != "ok" {
		t.Errorf("body=%+v", body)
	}
}

func TestReadyHandlerNamesFailures(t *testing.T) {
	rec := readyReq(map[string]ReadyCheck{
		"state": func(context.Context) error { return nil },
		"bus":   func(context.Context) error { return errors.New("not connected") },
	})
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("code=%d want 503", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "bus") || !strings.Contains(rec.Body.String(), "not connected") {
		t.Errorf("body should name the failing component: %s", rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), `"failed":["state"`) {
		t.Errorf("healthy component listed as failed: %s", rec.Body.String())
	}
}

func TestReadyHandlerEmptyChecksReady(t *testing.T) {
	rec := readyReq(nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("code=%d want 200 for no checks", rec.Code)
	}
}
