package authhandlers_test

import (
	"encoding/json"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"strings"
	"testing"

	"github.com/runwisp/station-backend/internal/testutil"

	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/platform/config"
)

type instanceBlock struct {
	SendmailEnabled    bool `json:"sendmailEnabled"`
	EmailEnabled       bool `json:"emailEnabled"`
	UpdateCheckEnabled bool `json:"updateCheckEnabled"`
	HasPassword        bool `json:"hasPassword"`
}

func getInstance(t *testing.T, c *http.Client, base string) instanceBlock {
	t.Helper()
	res, err := c.Get(base + "/api/v1/me")
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("me status = %d", res.StatusCode)
	}
	var out struct {
		Instance instanceBlock `json:"instance"`
	}
	if err := json.NewDecoder(res.Body).Decode(&out); err != nil {
		t.Fatal(err)
	}
	return out.Instance
}

func TestMeInstanceReportsConfiguration(t *testing.T) {
	cfg := config.APIConfig{CheckUpdates: true}
	cfg.Notify.SendmailPath = "/usr/sbin/sendmail"
	cfg.SMTP.Host = "smtp.example"
	srv, _, _ := newServerCfg(t, cfg, false)
	jar, _ := cookiejar.New(nil)
	client := &http.Client{Jar: jar}
	body := testutil.MustJSON(t, map[string]string{"email": "a@b.c", "password": "hunter2!", "name": "A", "setupToken": "test-setup"})
	if _, err := client.Post(srv.URL+"/api/v1/auth/signup", "application/json", strings.NewReader(body)); err != nil {
		t.Fatal(err)
	}

	got := getInstance(t, client, srv.URL)
	want := instanceBlock{SendmailEnabled: true, EmailEnabled: true, UpdateCheckEnabled: true, HasPassword: true}
	if got != want {
		t.Errorf("instance = %+v, want %+v", got, want)
	}
}

func TestMeInstanceDefaultsAndNoPassword(t *testing.T) {
	srv, repo, sessions := newServerCfg(t, config.APIConfig{}, false)
	// An account created through single sign-on has no password hash.
	user := domain.User{ID: "u-sso", Email: "sso@b.c", Name: "S"}
	repo.users[user.ID] = user
	repo.usersByEmail[user.Email] = user.ID
	sid, err := sessions.Create(t.Context(), user, "", "", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	jar, _ := cookiejar.New(nil)
	u, _ := url.Parse(srv.URL)
	jar.SetCookies(u, []*http.Cookie{{Name: "runwisp_session", Value: sid, Path: "/"}})

	if got := getInstance(t, &http.Client{Jar: jar}, srv.URL); got != (instanceBlock{}) {
		t.Errorf("instance = %+v, want everything off", got)
	}
}
