package orgshandlers_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/runwisp/station-backend/internal/auth/magiclink"
	"github.com/runwisp/station-backend/internal/platform/config"
	"github.com/runwisp/station-backend/internal/platform/dashurl"
	"github.com/runwisp/station-backend/internal/platform/timex"
	authsvc "github.com/runwisp/station-backend/internal/services/api/auth"
	"github.com/runwisp/station-backend/internal/services/api/orgmgmt"
	"github.com/runwisp/station-backend/internal/services/api/router"
	"github.com/runwisp/station-backend/internal/testutil"
	"github.com/runwisp/station-backend/internal/testutil/platformfake"
)

// ---------- harness ----------

type harness struct {
	srv         *httptest.Server
	repo        fullRepo
	sessions    *testutil.Sessions
	provisioner *stubProvisioner
	sender      *magiclink.Sender
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	return newHarnessWithInviter(t, nil, "")
}

// newHarnessWithInviter lets a test swap the invite sender and dashboard URL
// orgmgmt uses (nil = the real magiclink sender with SMTP unconfigured).
func newHarnessWithInviter(t *testing.T, inviter orgmgmt.Sender, dashURL string) *harness {
	t.Helper()
	repo := fullRepo{platformfake.New()}
	sessions := testutil.NewSessions(nil)
	provisioner := &stubProvisioner{}
	clock := timex.System()
	authCfg := config.AuthConfig{SecretKey: "test-secret", CookieName: "runwisp_session", InviteTTL: 24 * time.Hour}
	sender := magiclink.NewSender(repo, config.SMTPConfig{}, authCfg, clock)

	authService := authsvc.New(repo, sessions, sender, clock, authCfg, nil, authsvc.AccessPolicy{
		SignupMode: config.SignupOpen,
	})
	if _, err := authService.ArmSetup(context.Background(), "", "test-setup"); err != nil {
		t.Fatal(err)
	}
	if inviter == nil {
		inviter = sender
	}
	orgService := orgmgmt.New(repo, sessions, inviter, provisioner, nil, clock, authCfg, dashurl.New(dashURL, nil, nil), nil)
	orgService.SetLicense(&testutil.License{Kind: "pro"})

	cfg := config.APIConfig{}
	cfg.Auth = authCfg
	mux, _ := router.New(router.Deps{
		Sessions:  sessions,
		APITokens: orgService,
		Auth:      authService,
		OrgMgmt:   orgService,
	}, cfg)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return &harness{srv: srv, repo: repo, sessions: sessions, provisioner: provisioner, sender: sender}
}

// ---------- helpers ----------

func newClient(t *testing.T) *http.Client {
	t.Helper()
	jar, _ := cookiejar.New(nil)
	return &http.Client{Jar: jar}
}

func signup(t *testing.T, h *harness, c *http.Client, email, name string) {
	t.Helper()
	body := testutil.MustJSON(t, map[string]string{"email": email, "password": "hunter22!", "name": name, "setupToken": "test-setup"})
	res, err := c.Post(h.srv.URL+"/api/v1/auth/signup", "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("signup status = %d", res.StatusCode)
	}
}

func meDecode(t *testing.T, h *harness, c *http.Client) struct {
	User        struct{ Email string }     `json:"user"`
	ActiveOrg   *struct{ ID, Name string } `json:"activeOrg"`
	ActiveOrgID *string                    `json:"activeOrgId"`
	Permissions []string                   `json:"permissions"`
} {
	t.Helper()
	res, err := c.Get(h.srv.URL + "/api/v1/me")
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("me status = %d", res.StatusCode)
	}
	var out struct {
		User        struct{ Email string }     `json:"user"`
		ActiveOrg   *struct{ ID, Name string } `json:"activeOrg"`
		ActiveOrgID *string                    `json:"activeOrgId"`
		Permissions []string                   `json:"permissions"`
	}
	if err := json.NewDecoder(res.Body).Decode(&out); err != nil {
		t.Fatal(err)
	}
	return out
}

// ---------- tests ----------

func TestOrgsLifecycleEndToEnd(t *testing.T) {
	h := newHarness(t)
	alice := newClient(t)
	signup(t, h, alice, "a@x.com", "Alice")

	// 1. Alice creates the org.
	createRes, err := alice.Post(h.srv.URL+"/api/v1/orgs", "application/json", strings.NewReader(testutil.MustJSON(t, map[string]string{"name": "Acme"})))
	if err != nil {
		t.Fatal(err)
	}
	defer createRes.Body.Close()
	if createRes.StatusCode != http.StatusOK {
		t.Fatalf("create status = %d", createRes.StatusCode)
	}
	var created struct {
		Org struct{ ID, Name string } `json:"org"`
	}
	if err := json.NewDecoder(createRes.Body).Decode(&created); err != nil {
		t.Fatal(err)
	}
	if created.Org.ID == "" || created.Org.Name != "Acme" {
		t.Fatalf("org = %+v", created.Org)
	}

	// 2. Provisioner was called once; /me returns the org with ["*"].
	if len(h.provisioner.calls) != 1 || h.provisioner.calls[0] != created.Org.ID {
		t.Errorf("provisioner calls = %v", h.provisioner.calls)
	}
	me := meDecode(t, h, alice)
	if me.ActiveOrgID == nil || *me.ActiveOrgID != created.Org.ID {
		t.Errorf("active org = %v, want %q", me.ActiveOrgID, created.Org.ID)
	}
	if len(me.Permissions) != 1 || me.Permissions[0] != "*" {
		t.Errorf("perms = %v", me.Permissions)
	}
	if me.ActiveOrg == nil || me.ActiveOrg.Name != "Acme" {
		t.Errorf("activeOrg = %+v", me.ActiveOrg)
	}
	mineRes, err := alice.Get(h.srv.URL + "/api/v1/me/orgs?q=acm")
	if err != nil {
		t.Fatal(err)
	}
	defer mineRes.Body.Close()
	mine := decodeJSON(t, mineRes)
	if orgs, _ := mine["orgs"].([]any); len(orgs) != 1 || mine["total"] != float64(1) {
		t.Errorf("/me/orgs = %v", mine)
	}

	// 3. Alice invites Bob to the Developer role.
	roles, _ := h.repo.GetRolesByOrgID(context.Background(), created.Org.ID)
	var devID string
	for _, r := range roles {
		if r.Name == "Developer" {
			devID = r.ID
		}
	}
	if devID == "" {
		t.Fatal("Developer role missing")
	}
	inviteBody := testutil.MustJSON(t, map[string]any{"email": "b@x.com", "roles": []string{devID}})
	inviteRes, err := alice.Post(h.srv.URL+"/api/v1/orgs/"+created.Org.ID+"/members/invite", "application/json", strings.NewReader(inviteBody))
	if err != nil {
		t.Fatal(err)
	}
	defer inviteRes.Body.Close()
	if inviteRes.StatusCode != http.StatusOK {
		t.Fatalf("invite status = %d", inviteRes.StatusCode)
	}

	// 4. Capture Bob's token from the invite link (the store only has its hash).
	token := tokenFromInviteURL(t, decodeJSON(t, inviteRes))

	// 5. Bob signs up and accepts the invite.
	bob := newClient(t)
	signup(t, h, bob, "b@x.com", "Bob")
	acceptRes, err := bob.Post(h.srv.URL+"/api/v1/invites/accept", "application/json", strings.NewReader(testutil.MustJSON(t, map[string]string{"token": token})))
	if err != nil {
		t.Fatal(err)
	}
	defer acceptRes.Body.Close()
	if acceptRes.StatusCode != http.StatusOK {
		t.Fatalf("accept status = %d", acceptRes.StatusCode)
	}

	// 6. Bob's /me reflects the org and developer perms.
	bobMe := meDecode(t, h, bob)
	if bobMe.ActiveOrgID == nil || *bobMe.ActiveOrgID != created.Org.ID {
		t.Errorf("Bob active org = %v", bobMe.ActiveOrgID)
	}
	got := strings.Join(bobMe.Permissions, ",")
	if !strings.Contains(got, "tasks.*") {
		t.Errorf("Bob perms missing tasks.*: %s", got)
	}
}

func TestCreateOrgRequiresSignedIn(t *testing.T) {
	h := newHarness(t)
	res, err := http.Post(h.srv.URL+"/api/v1/orgs", "application/json", strings.NewReader(testutil.MustJSON(t, map[string]string{"name": "Acme"})))
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusUnauthorized {
		t.Errorf("status = %d, want 401", res.StatusCode)
	}
}

func TestActiveOrgMismatchRejected(t *testing.T) {
	h := newHarness(t)
	alice := newClient(t)
	signup(t, h, alice, "a@x.com", "Alice")

	// No org → no active org → /orgs/{id} should 403.
	res, err := alice.Get(h.srv.URL + "/api/v1/orgs/some-other-org")
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusForbidden {
		t.Errorf("status = %d, want 403", res.StatusCode)
	}
}

// Deleting an org takes the owner's password in the body: a wrong one (or
// none) is 422 and keeps the org.
func TestDeleteOrgRequiresPassword(t *testing.T) {
	h := newHarness(t)
	alice := newClient(t)
	signup(t, h, alice, "a@x.com", "Alice")
	res, err := alice.Post(h.srv.URL+"/api/v1/orgs", "application/json", strings.NewReader(testutil.MustJSON(t, map[string]string{"name": "Acme"})))
	if err != nil {
		t.Fatal(err)
	}
	var created struct {
		Org struct{ ID string } `json:"org"`
	}
	if err := json.NewDecoder(res.Body).Decode(&created); err != nil {
		t.Fatal(err)
	}
	res.Body.Close()

	del := func(body string) int {
		req, _ := http.NewRequest(http.MethodDelete, h.srv.URL+"/api/v1/orgs/"+created.Org.ID, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		res, err := alice.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		return res.StatusCode
	}
	for _, body := range []string{"", `{}`, `{"password":"wrong"}`} {
		if got := del(body); got != http.StatusUnprocessableEntity {
			t.Fatalf("body %q: status = %d, want 422", body, got)
		}
	}
	if got := del(`{"password":"hunter22!"}`); got != http.StatusNoContent {
		t.Fatalf("right password: status = %d, want 204", got)
	}
}
