package authhandlers_test

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/runwisp/station-backend/internal/auth/totp"
	"github.com/runwisp/station-backend/internal/testutil"
)

// call sends body as JSON (nil: a GET) and returns the answer, its body
// decoded.
func call(t *testing.T, client *http.Client, srv *httptest.Server, path string, body map[string]string) (*http.Response, map[string]any) {
	t.Helper()
	method, payload := http.MethodGet, io.Reader(nil)
	if body != nil {
		method, payload = http.MethodPost, strings.NewReader(testutil.MustJSON(t, body))
	}
	req, err := http.NewRequestWithContext(t.Context(), method, srv.URL+path, payload)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(res.Body)
	out := map[string]any{}
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &out); err != nil {
			t.Fatalf("%s: %q: %v", path, raw, err)
		}
	}
	return res, out
}

func newClient() *http.Client {
	jar, _ := cookiejar.New(nil)
	return &http.Client{Jar: jar}
}

func TestTwoFactorFlow(t *testing.T) {
	srv, sessions := newServer(t)
	owner, thief := newClient(), newClient()
	creds := func(code string) map[string]string {
		m := map[string]string{"email": "a@b.c", "password": "hunter2!"}
		if code != "" {
			m["code"] = code
		}
		return m
	}
	call(t, owner, srv, "/api/v1/auth/signup", map[string]string{"email": "a@b.c", "password": "hunter2!", "name": "A", "setupToken": "test-setup"})

	const path = "/api/v1/me/two-factor"
	if res, out := call(t, owner, srv, path, nil); res.StatusCode != http.StatusOK || out["enabled"] != false {
		t.Fatalf("status before = %d %v", res.StatusCode, out)
	}
	// Refusals must not read as a dead session (401) in the dash.
	pw := map[string]string{"password": "hunter2!"}
	if res, _ := call(t, owner, srv, path+"/setup", map[string]string{"password": "wrong"}); res.StatusCode != http.StatusUnprocessableEntity {
		t.Errorf("setup with a wrong password = %d, want 422", res.StatusCode)
	}
	res, setup := call(t, owner, srv, path+"/setup", pw)
	if res.StatusCode != http.StatusOK {
		t.Fatalf("setup = %d %v", res.StatusCode, setup)
	}
	code, err := totp.Code(setup["secret"].(string), totp.Step(time.Now()))
	if err != nil {
		t.Fatal(err)
	}
	res, enabled := call(t, owner, srv, path, map[string]string{"setupToken": setup["setupToken"].(string), "code": code})
	codes, _ := enabled["recoveryCodes"].([]any)
	if res.StatusCode != http.StatusOK || len(codes) != 10 {
		t.Fatalf("enable = %d %v", res.StatusCode, enabled)
	}

	// The step between password and code leaves nothing to use as a session.
	before := len(sessions.All())
	res, out := call(t, thief, srv, "/api/v1/auth/login", creds(""))
	if res.StatusCode != http.StatusOK || out["twoFactorRequired"] != true || out["user"] != nil {
		t.Fatalf("password alone = %d %v", res.StatusCode, out)
	}
	if len(res.Cookies()) != 0 || len(sessions.All()) != before {
		t.Fatalf("password alone started a session: cookies %v", res.Cookies())
	}
	if res, _ := call(t, thief, srv, "/api/v1/me", nil); res.StatusCode != http.StatusUnauthorized {
		t.Fatalf("/me after the password alone = %d, want 401", res.StatusCode)
	}
	if res, _ := call(t, thief, srv, "/api/v1/auth/login", creds(code)); res.StatusCode != http.StatusUnauthorized || len(res.Cookies()) != 0 {
		t.Fatalf("a used code = %d, cookies %v", res.StatusCode, res.Cookies())
	}

	if res, out := call(t, newClient(), srv, "/api/v1/auth/login", creds(codes[0].(string))); res.StatusCode != http.StatusOK || out["user"] == nil || len(res.Cookies()) == 0 {
		t.Fatalf("recovery code = %d %v", res.StatusCode, out)
	}
	if _, out := call(t, owner, srv, path, nil); out["enabled"] != true || out["recoveryCodesLeft"] != 9.0 {
		t.Errorf("status = %v", out)
	}
	if res, _ := call(t, owner, srv, path+"/setup", pw); res.StatusCode != http.StatusConflict {
		t.Errorf("setup while on = %d, want 409", res.StatusCode)
	}
	if res, _ := call(t, owner, srv, path+"/disable", pw); res.StatusCode != http.StatusNoContent {
		t.Errorf("disable = %d, want 204", res.StatusCode)
	}
	if res, out := call(t, thief, srv, "/api/v1/auth/login", creds("")); res.StatusCode != http.StatusOK || out["twoFactorRequired"] != false || out["user"] == nil {
		t.Errorf("sign-in once off = %d %v", res.StatusCode, out)
	}
}
