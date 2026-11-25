package licenseserver

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestLeaseMapsTheServersAnswers(t *testing.T) {
	var code int
	var body string
	var got Request
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/v1/lease" {
			t.Errorf("%s %s", r.Method, r.URL.Path)
		}
		_ = json.NewDecoder(r.Body).Decode(&got)
		w.WriteHeader(code)
		_, _ = w.Write([]byte(body))
	}))
	defer srv.Close()
	c := New(srv.URL + "/")
	ctx := context.Background()

	code, body = 200, `{"lease":"p.s"}`
	if r, err := c.Lease(ctx, Request{Key: "rwlic_a", InstallationID: "i", Users: 4, Move: true}); err != nil || r.Lease != "p.s" {
		t.Fatalf("lease: %+v %v", r, err)
	}
	if got.Key != "rwlic_a" || got.InstallationID != "i" || got.Users != 4 || !got.Move {
		t.Fatalf("request: %+v", got)
	}
	code, body = 409, `{"reason":"in_use","lastSeen":"2026-11-01T00:00:00Z"}`
	if r, err := c.Lease(ctx, Request{}); err != nil || r.Reason != "in_use" || r.LastSeen == nil {
		t.Fatalf("refusal: %+v %v", r, err)
	}
	for _, tc := range []struct {
		code int
		body string
	}{{503, `{}`}, {502, `<html>`}, {200, `{}`}, {403, `{}`}} {
		code, body = tc.code, tc.body
		if r, err := c.Lease(ctx, Request{}); err == nil {
			t.Fatalf("%d %s: %+v", tc.code, tc.body, r)
		}
	}
}
