package authhandlers_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/runwisp/station-backend/internal/testutil"

	"github.com/runwisp/station-backend/internal/platform/config"
	"github.com/runwisp/station-backend/internal/platform/timex"
	authsvc "github.com/runwisp/station-backend/internal/services/api/auth"
	"github.com/runwisp/station-backend/internal/services/api/router"
)

// --- helpers ---

func newServer(t *testing.T) (*httptest.Server, *fakeSessions) {
	return newServerWith(t, "false", false)
}

// newServerWith builds the test server with RUNWISP_AUTH_COOKIE_SECURE set to
// cookieSecure, serving TLS when tls is set.
func newServerWith(t *testing.T, cookieSecure string, tls bool) (*httptest.Server, *fakeSessions) {
	t.Helper()
	cfg := config.APIConfig{}
	cfg.Auth.CookieSecure = cookieSecure
	srv, _, sessions := newServerCfg(t, cfg, tls)
	return srv, sessions
}

// newServerCfg builds the test server from cfg, filling in the auth secret
// and cookie name.
func newServerCfg(t *testing.T, cfg config.APIConfig, tls bool) (*httptest.Server, *fakeRepo, *fakeSessions) {
	t.Helper()
	repo := newFakeRepo()
	sessions := newFakeSessions()
	cfg.Auth.SecretKey = "test-secret"
	cfg.Auth.CookieName = "runwisp_session"
	svc := authsvc.New(repo, sessions, fakeSender{}, timex.System(), cfg.Auth, nil, authsvc.AccessPolicy{
		SignupMode: config.SignupOpen,
	})
	if _, err := svc.ArmSetup(context.Background(), "", "test-setup"); err != nil {
		t.Fatal(err)
	}

	mux, _ := router.New(router.Deps{
		Sessions: sessions,
		Auth:     svc,
	}, cfg)
	srv := httptest.NewUnstartedServer(mux)
	if tls {
		srv.StartTLS()
	} else {
		srv.Start()
	}
	t.Cleanup(srv.Close)
	return srv, repo, sessions
}

// --- tests ---

func TestSignupSetsCookieAndReturnsUser(t *testing.T) {
	srv, _ := newServer(t)
	jar, _ := cookiejar.New(nil)
	client := &http.Client{Jar: jar}

	body := testutil.MustJSON(t, map[string]string{"email": "a@b.c", "password": "hunter2!", "name": "A", "setupToken": "test-setup"})
	res, err := client.Post(srv.URL+"/api/v1/auth/signup", "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("status = %d", res.StatusCode)
	}

	var setCookie *http.Cookie
	for _, c := range res.Cookies() {
		if c.Name == "runwisp_session" {
			setCookie = c
			break
		}
	}
	if setCookie == nil {
		t.Fatal("session cookie missing")
		return
	}
	if !setCookie.HttpOnly {
		t.Error("cookie not HttpOnly")
	}
	if setCookie.SameSite != http.SameSiteLaxMode {
		t.Errorf("SameSite = %v", setCookie.SameSite)
	}
	if setCookie.MaxAge <= 0 {
		t.Errorf("MaxAge = %d", setCookie.MaxAge)
	}

	var out struct {
		User struct {
			ID    string `json:"id"`
			Email string `json:"email"`
		} `json:"user"`
	}
	if err := json.NewDecoder(res.Body).Decode(&out); err != nil {
		t.Fatal(err)
	}
	if out.User.Email != "a@b.c" {
		t.Errorf("email = %q", out.User.Email)
	}
}

func TestMeRequiresSession(t *testing.T) {
	srv, _ := newServer(t)
	res, err := http.Get(srv.URL + "/api/v1/me")
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusUnauthorized {
		t.Errorf("status = %d, want 401", res.StatusCode)
	}
}

func TestSignupThenMeFlow(t *testing.T) {
	srv, _ := newServer(t)
	jar, _ := cookiejar.New(nil)
	client := &http.Client{Jar: jar}

	body := testutil.MustJSON(t, map[string]string{"email": "a@b.c", "password": "hunter2!", "name": "A", "setupToken": "test-setup"})
	if _, err := client.Post(srv.URL+"/api/v1/auth/signup", "application/json", strings.NewReader(body)); err != nil {
		t.Fatal(err)
	}

	res, err := client.Get(srv.URL + "/api/v1/me")
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("me status = %d", res.StatusCode)
	}
	var out struct {
		User struct {
			Email string `json:"email"`
		} `json:"user"`
		ActiveOrg   *struct{ ID string } `json:"activeOrg"`
		ActiveOrgID *string              `json:"activeOrgId"`
	}
	if err := json.NewDecoder(res.Body).Decode(&out); err != nil {
		t.Fatal(err)
	}
	if out.User.Email != "a@b.c" {
		t.Errorf("email = %q", out.User.Email)
	}
	if out.ActiveOrg != nil {
		t.Errorf("activeOrg = %v, want null", out.ActiveOrg)
	}
	if out.ActiveOrgID != nil {
		t.Errorf("activeOrgId = %v, want null", *out.ActiveOrgID)
	}
}

func TestLogoutClearsCookieAnd401sAfter(t *testing.T) {
	srv, sessions := newServer(t)
	jar, _ := cookiejar.New(nil)
	client := &http.Client{Jar: jar}

