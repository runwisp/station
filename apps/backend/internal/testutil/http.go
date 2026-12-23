package testutil

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/runwisp/station-backend/internal/core"
)

// SessionCookie is the session cookie's name in the handler tests' servers.
const SessionCookie = "runwisp_session"

// SessionClient returns a client whose requests to srvURL carry session id.
func SessionClient(t testing.TB, srvURL, id string) *http.Client {
	t.Helper()
	u, err := url.Parse(srvURL)
	if err != nil {
		t.Fatal(err)
	}
	jar, _ := cookiejar.New(nil)
	jar.SetCookies(u, []*http.Cookie{{Name: SessionCookie, Value: id, Path: "/"}})
	return &http.Client{Jar: jar}
}

// AuthedClient puts a session of user-1 in orgID with perms into sessions and
// returns a client carrying it.
func AuthedClient(t testing.TB, srvURL string, sessions *Sessions, orgID string, perms ...string) *http.Client {
	t.Helper()
	id := "test-session-" + orgID + "-" + strings.Join(perms, ",")
	sessions.Put(core.Session{
		ID:          id,
		UserID:      "user-1",
		ActiveOrgID: orgID,
		Permissions: perms,
		ExpiresAt:   time.Now().Add(time.Hour),
	})
	return SessionClient(t, srvURL, id)
}

// Do sends body ("" for none) as JSON with the given extra headers.
func Do(t testing.TB, c *http.Client, method, url, body string, headers ...map[string]string) *http.Response {
	t.Helper()
	var rdr io.Reader
	if body != "" {
		rdr = strings.NewReader(body)
	}
	req, err := http.NewRequest(method, url, rdr)
	if err != nil {
		t.Fatal(err)
	}
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	for _, h := range headers {
		for k, v := range h {
			req.Header.Set(k, v)
		}
	}
	res, err := c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	return res
}

// Decode reads res's JSON body into v and closes it.
func Decode(t testing.TB, res *http.Response, v any) {
	t.Helper()
	defer res.Body.Close()
	if err := json.NewDecoder(res.Body).Decode(v); err != nil {
		t.Fatalf("decode: %v", err)
	}
}

// GetJSON gets url as session id and returns the status and the JSON object in
// the body, if it is one.
func GetJSON(t testing.TB, url, id string) (int, map[string]any) {
	t.Helper()
	res := Do(t, http.DefaultClient, http.MethodGet, url, "", map[string]string{"Cookie": SessionCookie + "=" + id})
	defer res.Body.Close()
	var body map[string]any
	_ = json.NewDecoder(res.Body).Decode(&body)
	return res.StatusCode, body
}
