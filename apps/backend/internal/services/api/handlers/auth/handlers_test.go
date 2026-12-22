package authhandlers_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/runwisp/station-backend/internal/platform/config"
	"github.com/runwisp/station-backend/internal/platform/timex"
	authsvc "github.com/runwisp/station-backend/internal/services/api/auth"
	"github.com/runwisp/station-backend/internal/services/api/router"
	"github.com/runwisp/station-backend/internal/testutil"
	"github.com/runwisp/station-backend/internal/testutil/platformfake"
)

// --- helpers ---

func newServer(t *testing.T) (*httptest.Server, *testutil.Sessions) {
	return newServerWith(t, "false", false)
}

// newServerWith builds the test server with RUNWISP_AUTH_COOKIE_SECURE set to
// cookieSecure, serving TLS when tls is set.
func newServerWith(t *testing.T, cookieSecure string, tls bool) (*httptest.Server, *testutil.Sessions) {
	t.Helper()
	cfg := config.APIConfig{}
	cfg.Auth.CookieSecure = cookieSecure
	srv, _, sessions := newServerCfg(t, cfg, tls)
	return srv, sessions
}

// newServerCfg builds the test server from cfg, filling in the auth secret
// and cookie name.
func newServerCfg(t *testing.T, cfg config.APIConfig, tls bool) (*httptest.Server, *platformfake.Repo, *testutil.Sessions) {
	t.Helper()
	repo := platformfake.New()
	sessions := testutil.NewSessions(nil)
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

	body := testutil.MustJSON(t, map[string]string{"email": "a@b.c", "password": "hunter2!", "name": "A", "setupToken": "test-setup"})
	if _, err := client.Post(srv.URL+"/api/v1/auth/signup", "application/json", strings.NewReader(body)); err != nil {
		t.Fatal(err)
	}
	if len(sessions.All()) != 1 {
		t.Fatalf("sessions = %d", len(sessions.All()))
	}

	res, err := client.Post(srv.URL+"/api/v1/auth/logout", "application/json", strings.NewReader("{}"))
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode/100 != 2 {
		t.Errorf("logout status = %d", res.StatusCode)
	}
	if len(sessions.All()) != 0 {
		t.Errorf("sessions remain: %d", len(sessions.All()))
	}

	res2, err := client.Get(srv.URL + "/api/v1/me")
	if err != nil {
		t.Fatal(err)
	}
	defer res2.Body.Close()
	if res2.StatusCode != http.StatusUnauthorized {
		t.Errorf("post-logout /me status = %d, want 401", res2.StatusCode)
	}
}

func TestSignupRejectsDuplicateEmail(t *testing.T) {
	srv, _ := newServer(t)
	body := testutil.MustJSON(t, map[string]string{"email": "a@b.c", "password": "hunter2!", "name": "A", "setupToken": "test-setup"})
	if _, err := http.Post(srv.URL+"/api/v1/auth/signup", "application/json", strings.NewReader(body)); err != nil {
		t.Fatal(err)
	}
	res, err := http.Post(srv.URL+"/api/v1/auth/signup", "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusConflict {
		t.Errorf("status = %d, want 409", res.StatusCode)
	}
}

func TestSignupRejectsPasswordOver72Bytes(t *testing.T) {
	srv, _ := newServer(t)
	// 30 characters passes maxLength but is 90 bytes, over bcrypt's limit.
	for _, pw := range []string{strings.Repeat("a", 73), strings.Repeat("ž€", 15)} {
		body := testutil.MustJSON(t, map[string]string{"email": "a@b.c", "password": pw, "name": "A", "setupToken": "test-setup"})
		res, err := http.Post(srv.URL+"/api/v1/auth/signup", "application/json", strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		_ = res.Body.Close()
		if res.StatusCode != http.StatusUnprocessableEntity {
			t.Errorf("len %d: status = %d, want 422", len(pw), res.StatusCode)
		}
	}
}

func TestLoginInvalidCredentials(t *testing.T) {
	srv, _ := newServer(t)
	body := testutil.MustJSON(t, map[string]string{"email": "nope@x.y", "password": "wrong"})
	res, err := http.Post(srv.URL+"/api/v1/auth/login", "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusUnauthorized {
		t.Errorf("status = %d, want 401", res.StatusCode)
	}
}

func TestHealthz(t *testing.T) {
	srv, _ := newServer(t)
	res, err := http.Get(srv.URL + "/healthz")
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Errorf("status = %d", res.StatusCode)
	}
	var out struct {
		Status  string `json:"status"`
		Version string `json:"version"`
	}
	if err := json.NewDecoder(res.Body).Decode(&out); err != nil {
		t.Fatal(err)
	}
	if out.Status != "ok" {
		t.Errorf("status = %q", out.Status)
	}
	// The public listener must not advertise the exact release.
	if out.Version != "" {
		t.Errorf("public /healthz leaked version %q", out.Version)
	}
}

// The sign-in pages read this before anyone has a session, so it must be
// public, and it must never carry a secret.
func TestAuthConfigIsPublic(t *testing.T) {
	srv, _ := newServer(t)
	res, err := http.Get(srv.URL + "/api/v1/auth/config")
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", res.StatusCode)
	}
	var body map[string]any
	if err := json.NewDecoder(res.Body).Decode(&body); err != nil {
		t.Fatal(err)
	}
	if body["signupMode"] != "open" || body["needsSetup"] != true || body["emailEnabled"] != false {
		t.Errorf("body = %v", body)
	}
}

// By default the session cookie is Secure only when the request came over
// HTTPS: a plain-HTTP LAN install must keep its sessions.
func TestSessionCookieSecureFollowsRequest(t *testing.T) {
	for _, tc := range []struct {
		tls  bool
		want bool
	}{{false, false}, {true, true}} {
		srv, _ := newServerWith(t, "auto", tc.tls)
		body := `{"email":"a@b.test","password":"hunter22!","name":"A","setupToken":"test-setup"}`
		req, _ := http.NewRequest(http.MethodPost, srv.URL+"/api/v1/auth/signup", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		// A forged header from an untrusted peer must not flip it.
		req.Header.Set("X-Forwarded-Proto", "https")
		res, err := srv.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		cookies := res.Cookies()
		if len(cookies) != 1 || cookies[0].Secure != tc.want {
			t.Errorf("tls=%v: cookies=%v, want one with Secure=%v", tc.tls, cookies, tc.want)
		}
	}
}
