package licensehandlers_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/runwisp/station-backend/internal/testutil"

	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/platform/config"
	"github.com/runwisp/station-backend/internal/services/api/router"
)

type license struct {
	core.License
	set *string
}

func (l license) SetKey(_ context.Context, key string) error {
	if key == "rwlic_bad" {
		return &core.LicenseKeyError{Reason: "the license server doesn't know this key"}
	}
	*l.set = key
	return nil
}

func (license) Status() core.LicenseStatus {
	return core.LicenseStatus{Kind: "pro", Limit: 50, Machines: 51}
}

// Only the installation operator sees the installation-wide counts; another
// org's admin sees just that it is over.
func TestLicenseCountsOnlyForTheOperator(t *testing.T) {
	cfg := config.APIConfig{}
	cfg.Auth = config.AuthConfig{CookieName: "s"}
	mux, _ := router.New(router.Deps{
		Sessions: testutil.NewSessions(map[string]core.Session{
			"operator": {ID: "operator", UserID: "u1", ActiveOrgID: "org-1", Permissions: []string{"org.manage"}},
			"admin":    {ID: "admin", UserID: "u2", ActiveOrgID: "org-2", Permissions: []string{"org.manage"}},
			"reader":   {ID: "reader", UserID: "u3", ActiveOrgID: "org-1", Permissions: []string{"org.read"}},
		}),
		License:              license{set: new(string)},
		InstallationOperator: func(context.Context) (string, error) { return "u1", nil },
	}, cfg)
	srv := httptest.NewServer(mux)
	defer srv.Close()

	get := func(sess string) (int, map[string]any) {
		t.Helper()
		req, _ := http.NewRequest(http.MethodGet, srv.URL+"/api/v1/license", nil)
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

	if code, _ := get("reader"); code != http.StatusForbidden {
		t.Fatalf("without org.manage: %d", code)
	}
	code, body := get("operator")
	if code != http.StatusOK || body["machines"] != 51.0 || body["limit"] != 50.0 || body["over"] != true {
		t.Fatalf("operator: %d %v", code, body)
	}
	code, body = get("admin")
	if code != http.StatusOK || body["over"] != true {
		t.Fatalf("admin: %d %v", code, body)
	}
	if _, ok := body["machines"]; ok {
		t.Fatalf("admin sees the count: %v", body)
	}
	if _, ok := body["limit"]; ok {
		t.Fatalf("admin sees the limit: %v", body)
	}
}

func TestOnlyTheOperatorSetsTheKey(t *testing.T) {
	cfg := config.APIConfig{}
	cfg.Auth = config.AuthConfig{CookieName: "s"}
	set := ""
	mux, _ := router.New(router.Deps{
		Sessions: testutil.NewSessions(map[string]core.Session{
			"operator": {ID: "operator", UserID: "u1", ActiveOrgID: "org-1", Permissions: []string{"org.manage"}},
			"admin":    {ID: "admin", UserID: "u2", ActiveOrgID: "org-2", Permissions: []string{"org.manage"}},
		}),
		License:              license{set: &set},
		InstallationOperator: func(context.Context) (string, error) { return "u1", nil },
	}, cfg)
	srv := httptest.NewServer(mux)
	defer srv.Close()

	put := func(sess, key string) int {
		t.Helper()
		req, _ := http.NewRequest(http.MethodPut, srv.URL+"/api/v1/license/key", strings.NewReader(`{"key":"`+key+`"}`))
		req.Header.Set("Content-Type", "application/json")
		req.AddCookie(&http.Cookie{Name: "s", Value: sess})
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		return res.StatusCode
	}
	if code := put("admin", "rwlic_good"); code != http.StatusForbidden || set != "" {
		t.Fatalf("admin: %d %q", code, set)
	}
	if code := put("operator", "rwlic_bad"); code != http.StatusUnprocessableEntity {
		t.Fatalf("refused key: %d", code)
	}
	if code := put("operator", "rwlic_good"); code != http.StatusOK || set != "rwlic_good" {
		t.Fatalf("operator: %d %q", code, set)
	}
}
