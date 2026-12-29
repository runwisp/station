package router

import (
	"net/http"
	"net/http/httptest"
	"regexp"
	"runtime/pprof"
	"slices"
	"testing"

	"github.com/danielgtaylor/huma/v2"

	"github.com/runwisp/station-backend/internal/platform/config"
)

// TestRoutesRegistered ensures every operation we expect lands in the OpenAPI
// document when the router is constructed against zero-value deps.
func TestRoutesRegistered(t *testing.T) {
	cfg := config.APIConfig{}
	_, api := New(Deps{}, cfg)

	wantPaths := []string{
		"/healthz",
		"/api/v1/auth/signup",
		"/api/v1/auth/login",
		"/api/v1/auth/logout",
		"/api/v1/auth/forgot-password",
		"/api/v1/auth/reset-password",
		"/api/v1/auth/verify-email",
		"/api/v1/me",
		"/api/v1/me/active-org",
		"/api/v1/orgs",
		"/api/v1/orgs/{orgId}",
		"/api/v1/orgs/{orgId}/members",
		"/api/v1/orgs/{orgId}/members/invite",
		"/api/v1/orgs/{orgId}/members/{memberId}",
		"/api/v1/orgs/{orgId}/roles",
		"/api/v1/orgs/{orgId}/roles/{roleId}",
		"/api/v1/invites/accept",
		"/api/v1/orgs/{orgId}/tasks",
		"/api/v1/orgs/{orgId}/tasks/{taskId}",
		"/api/v1/orgs/{orgId}/tasks/{taskId}/runs",
		"/api/v1/orgs/{orgId}/tasks/{taskId}/runs/{runId}",
		"/api/v1/orgs/{orgId}/runners",
		"/api/v1/orgs/{orgId}/runners/{runnerId}",
		"/api/v1/orgs/{orgId}/runners/{runnerId}/connections",
		"/api/v1/orgs/{orgId}/runners/{runnerId}/runs",
		"/api/v1/orgs/{orgId}/runners/{runnerId}/tokens",
		"/api/v1/orgs/{orgId}/runners/{runnerId}/tokens/{hash}",
	}
	doc := api.OpenAPI()
	for _, p := range wantPaths {
		if doc.Paths[p] == nil {
			t.Errorf("missing path %q", p)
		}
	}

	// huma drops the parameters of an anonymous field of an unexported type without a word.
	param := regexp.MustCompile(`{(\w+)}`)
	for path, item := range doc.Paths {
		for _, op := range []*huma.Operation{item.Get, item.Post, item.Put, item.Patch, item.Delete} {
			if op == nil {
				continue
			}
			for _, m := range param.FindAllStringSubmatch(path, -1) {
				if !slices.ContainsFunc(op.Parameters, func(p *huma.Param) bool { return p.In == "path" && p.Name == m[1] }) {
					t.Errorf("%s does not read %s", op.OperationID, m[0])
				}
			}
		}
	}
}

// TestAPINoStoreDefault pins the shared-proxy safety default: every /api/* response is
// no-store unless its handler says otherwise, and non-API paths are untouched.
func TestAPINoStoreDefault(t *testing.T) {
	mux, _ := New(Deps{}, config.APIConfig{})
	mux.Get("/api/v1/stream-like", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Cache-Control", "no-cache") // as sse.prepSSEStream does
	})
	for path, want := range map[string]string{
		"/api/v1/nope":        "no-store", // even chi's 404
		"/api/v1/stream-like": "no-cache", // a handler's own policy wins
		"/healthz":            "",
	} {
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if got := rec.Header().Get("Cache-Control"); got != want {
			t.Errorf("GET %s Cache-Control = %q, want %q", path, got, want)
		}
	}
}

func TestProfileOrgLabelsOrgRequests(t *testing.T) {
	for path, want := range map[string]string{
		"/api/v1/orgs/o1/tasks": "o1",
		"/api/v1/orgs/o2":       "o2",
		"/api/v1/me":            "",
	} {
		var got string
		h := profileOrg(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
			got, _ = pprof.Label(r.Context(), "org")
		}))
		h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, path, nil))
		if got != want {
			t.Errorf("%s: org label %q, want %q", path, got, want)
		}
	}
}
