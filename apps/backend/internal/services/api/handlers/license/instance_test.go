package licensehandlers_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/runwisp/station-backend/internal/testutil"

	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/platform/config"
	"github.com/runwisp/station-backend/internal/services/api/instancemgmt"
	"github.com/runwisp/station-backend/internal/services/api/router"
)

type platform struct{}

func (platform) ListInstanceOrganizationPage(context.Context, string, string, string, int) ([]domain.InstanceOrg, error) {
	return []domain.InstanceOrg{{ID: "org-1", Name: "Acme", Members: 2}}, nil
}

func (platform) CountInstanceOrganizations(context.Context, string, int) (int, error) { return 1, nil }

func (platform) ListInstanceUserPage(context.Context, string, time.Time, string, int) ([]domain.InstanceUser, error) {
	return []domain.InstanceUser{{ID: "u1", Email: "op@example.com", CreatedAt: time.Unix(0, 0)}}, nil
}

func (platform) CountInstanceUsers(context.Context, string, int) (int, error) { return 1, nil }
func (platform) CountUsers(context.Context) (int64, error)                    { return 1, nil }

type runners struct{}

func (runners) RunnerCount(context.Context, string) (int, error) { return 3, nil }

type live struct{}

func (live) LiveMachines() []string { return []string{"m1", "m2"} }

// Only the installation operator's own session reads the instance overview.
func TestInstanceOnlyForTheOperator(t *testing.T) {
	cfg := config.APIConfig{}
	cfg.Auth = config.AuthConfig{CookieName: "s"}
	cfg.Access.SignupMode = "disabled"
	mux, _ := router.New(router.Deps{
		Sessions: testutil.NewSessions(map[string]core.Session{
			"operator": {ID: "operator", UserID: "u1"},
			"token":    {ID: "apikey:t", UserID: "u1", ActiveOrgID: "org-1", APIToken: true, Permissions: []string{"*"}},
			"owner":    {ID: "owner", UserID: "u2", ActiveOrgID: "org-1", Permissions: []string{"*"}},
		}),
		License:              license{},
		InstallationOperator: func(context.Context) (string, error) { return "u1", nil },
		Instance:             instancemgmt.New(platform{}, runners{}),
		LiveMachines:         live{},
	}, cfg)
	srv := httptest.NewServer(mux)
	defer srv.Close()

	get := func(sess string, path ...string) (int, map[string]any) {
		t.Helper()
		req, _ := http.NewRequest(http.MethodGet, srv.URL+"/api/v1/instance"+strings.Join(path, ""), nil)
		req.AddCookie(&http.Cookie{Name: "s", Value: sess})
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		var body map[string]any
		_ = json.NewDecoder(res.Body).Decode(&body)
		return res.StatusCode, body
	}

	for _, sess := range []string{"owner", "token"} {
		for _, path := range []string{"", "/orgs", "/users"} {
			if code, _ := get(sess, path); code != http.StatusForbidden {
				t.Errorf("%s %q: %d, want 403", sess, path, code)
			}
		}
	}
	code, body := get("operator")
	if code != http.StatusOK || body["signupMode"] != "disabled" {
		t.Fatalf("operator: %d %v", code, body)
	}
	lic := body["license"].(map[string]any)
	if lic["machines"] != 51.0 || lic["connectedNow"] != 2.0 || lic["limit"] != 50.0 || lic["over"] != true {
		t.Errorf("license: %v", lic)
	}
	_, body = get("operator", "/orgs")
	orgs, _ := body["orgs"].([]any)
	if len(orgs) != 1 || orgs[0].(map[string]any)["runners"] != 3.0 || orgs[0].(map[string]any)["members"] != 2.0 || body["total"] != 1.0 {
		t.Errorf("orgs: %v", body)
	}
	_, body = get("operator", "/users")
	if users, _ := body["users"].([]any); len(users) != 1 || users[0].(map[string]any)["verified"] != false {
		t.Errorf("users: %v", body)
	}
	if code, _ := get("operator", "/users?after=garbage"); code != http.StatusBadRequest {
		t.Errorf("bad cursor: %d, want 400", code)
	}
}
