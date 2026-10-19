package middleware

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humachi"
	"github.com/go-chi/chi/v5"

	"github.com/runwisp/station-backend/internal/core"
)

// fakeTokens accepts exactly "rwapi_good", scoped to org "orgA" with tasks.run.
type fakeTokens struct{}

func (fakeTokens) AuthenticateAPIToken(_ context.Context, token string) (core.Session, bool, error) {
	if token == "rwapi_paused" {
		return core.Session{}, false, core.ErrAPITokenPaused
	}
	if token != "rwapi_good" {
		return core.Session{}, false, nil
	}
	return core.Session{ID: "apikey:1", UserID: "creator", ActiveOrgID: "orgA", Permissions: []string{"tasks.run"}, APIToken: true}, true, nil
}

func bearerRouter(t *testing.T) http.Handler {
	t.Helper()
	mux := chi.NewRouter()
	mux.Use(Auth(newFakeStore(map[string]core.Session{"cookie": testSession()}), testCfg()))
	mux.Use(BearerAuth(fakeTokens{}))
	api := humachi.New(mux, huma.DefaultConfig("t", "1"))
	api.UseMiddleware(Permissions(api, nil, nil, nil))

	type out struct{ Body struct{} }
	huma.Register(api, huma.Operation{
		OperationID: "run", Method: http.MethodPost, Path: "/orgs/{orgId}/run",
		Metadata: map[string]any{MetaPermissions: []string{"tasks.run"}},
	}, func(context.Context, *struct {
		OrgID string `path:"orgId"`
	}) (*out, error) {
		return &out{}, nil
	})
	huma.Register(api, huma.Operation{
		OperationID: "manage", Method: http.MethodPost, Path: "/orgs/{orgId}/manage",
		Metadata: map[string]any{MetaPermissions: []string{"org.manage"}},
	}, func(context.Context, *struct {
		OrgID string `path:"orgId"`
	}) (*out, error) {
		return &out{}, nil
	})
	huma.Register(api, huma.Operation{
		OperationID: "me", Method: http.MethodGet, Path: "/me",
	}, func(context.Context, *struct{}) (*out, error) { return &out{}, nil })
	return mux
}

func TestBearerAuth(t *testing.T) {
	h := bearerRouter(t)
	cases := []struct {
		name, method, path, auth, cookie string
		want                             int
	}{
		{"token ok", "POST", "/orgs/orgA/run", "Bearer rwapi_good", "", 200},
		{"wrong org rejected", "POST", "/orgs/orgB/run", "Bearer rwapi_good", "", 403},
		{"missing permission rejected", "POST", "/orgs/orgA/manage", "Bearer rwapi_good", "", 403},
		{"non-org endpoint rejected", "GET", "/me", "Bearer rwapi_good", "", 403},
		{"unknown/revoked/expired token", "POST", "/orgs/orgA/run", "Bearer rwapi_bad", "", 401},
		{"bad token does not fall back to cookie", "GET", "/me", "Bearer rwapi_bad", "cookie", 401},
		{"cookie session still works", "GET", "/me", "", "cookie", 200},
		{"paused token says why", "POST", "/orgs/orgA/run", "Bearer rwapi_paused", "", 401},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			req := httptest.NewRequest(c.method, c.path, nil)
			if c.auth != "" {
				req.Header.Set("Authorization", c.auth)
			}
			if c.cookie != "" {
				req.AddCookie(&http.Cookie{Name: "runwisp_session", Value: c.cookie})
			}
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			if rec.Code != c.want {
				t.Fatalf("status = %d, want %d: %s", rec.Code, c.want, rec.Body.String())
			}
			if c.auth == "Bearer rwapi_paused" && !strings.Contains(rec.Body.String(), "single sign-on") {
				t.Errorf("paused token body = %s, want the reason", rec.Body.String())
			}
		})
	}
}

