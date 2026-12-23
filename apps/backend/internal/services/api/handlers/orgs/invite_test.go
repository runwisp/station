package orgshandlers_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/runwisp/station-backend/internal/auth/magiclink"
	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/testutil"
)

// emailedSender stands in for a Sender whose SMTP delivery succeeded.
type emailedSender struct{}

func (emailedSender) SendOrgInvite(context.Context, string, string, string, string, *time.Location) (string, error) {
	return "tok", nil
}

func (emailedSender) RevokeOrgInvite(context.Context, string, string) error { return nil }

func (emailedSender) ReissueOrgInvite(context.Context, string, string) (string, error) {
	return "tok", nil
}

func (emailedSender) VerifyTokenForIdentifier(string, string, time.Time, time.Time) error {
	return nil
}

func postInvite(t *testing.T, h *harness, c *http.Client, orgID string) (int, map[string]any) {
	t.Helper()
	res, err := c.Post(h.srv.URL+"/api/v1/orgs/"+orgID+"/members/invite", "application/json",
		strings.NewReader(testutil.MustJSON(t, map[string]any{"email": "b@x.com"})))
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	return res.StatusCode, decodeJSON(t, res)
}

func TestInviteWithoutSMTPReturnsInviteURL(t *testing.T) {
	h := newHarnessWithInviter(t, nil, "https://dash.example")
	alice := newClient(t)
	signup(t, h, alice, "a@x.com", "Alice")
	orgID := createOrg(t, h, alice, "Acme")

	status, body := postInvite(t, h, alice, orgID)
	if status != http.StatusOK {
		t.Fatalf("invite status = %d", status)
	}
	token := tokenFromInviteURL(t, body)
	if want := magiclink.InviteLink("https://dash.example", token); body["inviteUrl"] != want {
		t.Fatalf("inviteUrl = %v, want %q", body["inviteUrl"], want)
	}
	// The store keeps only the token's hash: a leaked row is not a usable link.
	for _, v := range h.repo.Verifications {
		if strings.HasPrefix(v.Identifier, "invite:") && v.Value != magiclink.TokenHash(token) {
			t.Errorf("stored value = %q, want the token's SHA-256", v.Value)
		}
	}
}

func TestInviteWithoutSMTPOrDashURLReturnsRelativeLink(t *testing.T) {
	h := newHarness(t)
	alice := newClient(t)
	signup(t, h, alice, "a@x.com", "Alice")
	orgID := createOrg(t, h, alice, "Acme")

	_, body := postInvite(t, h, alice, orgID)
	link, _ := body["inviteUrl"].(string)
	if !strings.HasPrefix(link, "/invite/") {
		t.Fatalf("inviteUrl = %q, want relative accept link", link)
	}
}

func TestInviteEmailedOmitsInviteURL(t *testing.T) {
	h := newHarnessWithInviter(t, emailedSender{}, "https://dash.example")
	alice := newClient(t)
	signup(t, h, alice, "a@x.com", "Alice")
	orgID := createOrg(t, h, alice, "Acme")

	status, body := postInvite(t, h, alice, orgID)
	if status != http.StatusOK {
		t.Fatalf("invite status = %d", status)
	}
	if _, ok := body["inviteUrl"]; ok {
		t.Fatalf("inviteUrl present despite email being sent: %v", body)
	}
}

func decodeJSON(t *testing.T, res *http.Response) map[string]any {
	t.Helper()
	var out map[string]any
	if err := json.NewDecoder(res.Body).Decode(&out); err != nil {
		t.Fatal(err)
	}
	return out
}

// sessionClient seeds a session for userID scoped to orgID with exactly perms,
// so permission-denied paths can be hit without building a member through
// the invite flow.
func sessionClient(t *testing.T, h *harness, userID, orgID string, perms ...string) *http.Client {
	t.Helper()
	id := userID + "." + orgID + "." + strings.Join(perms, ",")
	// Org routes read the membership on every request, so the user is a
	// member holding perms directly.
	uid := userID
	_, _ = h.repo.InsertMember(context.Background(), domain.Member{
		ID: "m-" + id, OrgID: orgID, UserID: &uid, Permissions: perms, Status: domain.MemberActive,
	})
	h.sessions.Put(core.Session{ID: id, UserID: userID, ActiveOrgID: orgID, Permissions: perms, ExpiresAt: time.Now().Add(time.Hour)})
	c := newClient(t)
	u, _ := url.Parse(h.srv.URL)
	c.Jar.SetCookies(u, []*http.Cookie{{Name: "runwisp_session", Value: id, Path: "/"}})
	return c
}

// call sends body (nil = none) as JSON and returns the status and the decoded
// JSON object (nil for an empty body).
func call(t *testing.T, h *harness, c *http.Client, method, path string, body any) (int, map[string]any) {
	t.Helper()
	payload := ""
	if body != nil {
		payload = testutil.MustJSON(t, body)
	}
	req, err := http.NewRequest(method, h.srv.URL+path, strings.NewReader(payload))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	var out map[string]any
	_ = json.NewDecoder(res.Body).Decode(&out)
	return res.StatusCode, out
}

// tokenFromInviteURL extracts the token from an invite response's inviteUrl
// (the store only holds its hash).
func tokenFromInviteURL(t *testing.T, body map[string]any) string {
	t.Helper()
	link, _ := body["inviteUrl"].(string)
	i := strings.LastIndex(link, "/invite/")
	if i < 0 {
		t.Fatalf("no invite link in %v", body)
	}
	token, err := url.PathUnescape(link[i+len("/invite/"):])
	if err != nil || token == "" {
		t.Fatalf("bad invite link %q: %v", link, err)
	}
	return token
}

func TestInviteLookupAndAccept(t *testing.T) {
	h := newHarness(t)
	alice := newClient(t)
	signup(t, h, alice, "a@x.com", "Alice")
	orgID := createOrg(t, h, alice, "Acme")
	status, body := postInvite(t, h, alice, orgID)
	if status != http.StatusOK {
		t.Fatalf("invite status = %d", status)
	}
	token := tokenFromInviteURL(t, body)

	// Lookup is public and does not consume the token.
	status, info := call(t, h, http.DefaultClient, "POST", "/api/v1/invites/lookup", map[string]string{"token": token})
	if status != http.StatusOK || info["orgName"] != "Acme" || info["email"] != "b@x.com" || info["hasAccount"] != false {
		t.Fatalf("lookup: status %d body %v", status, info)
	}

	// Accept needs a session.
	if status, _ := call(t, h, http.DefaultClient, "POST", "/api/v1/invites/accept", map[string]string{"token": token}); status != http.StatusUnauthorized {
		t.Errorf("anonymous accept status = %d, want 401", status)
	}

	// Someone else's account can't take it.
	carol := newClient(t)
	signup(t, h, carol, "c@x.com", "Carol")
	if status, _ := call(t, h, carol, "POST", "/api/v1/invites/accept", map[string]string{"token": token}); status != http.StatusForbidden {
		t.Errorf("mismatched email accept status = %d, want 403", status)
	}

	bob := newClient(t)
	signup(t, h, bob, "b@x.com", "Bob")
	status, out := call(t, h, bob, "POST", "/api/v1/invites/accept", map[string]string{"token": token})
	org, _ := out["org"].(map[string]any)
	if status != http.StatusOK || org["id"] != orgID {
		t.Fatalf("accept: status %d body %v", status, out)
	}

	// Single use: the consumed token is now invalid for both endpoints.
	if status, _ := call(t, h, bob, "POST", "/api/v1/invites/accept", map[string]string{"token": token}); status != http.StatusBadRequest {
		t.Errorf("reused token accept status = %d, want 400", status)
	}
	if status, _ := call(t, h, bob, "POST", "/api/v1/invites/lookup", map[string]string{"token": token}); status != http.StatusBadRequest {
		t.Errorf("reused token lookup status = %d, want 400", status)
	}
}

func TestInviteTokenValidation(t *testing.T) {
	h := newHarness(t)
	alice := newClient(t)
	signup(t, h, alice, "a@x.com", "Alice")

	for _, tc := range []struct {
		token string
		want  int
	}{
		{"", http.StatusUnprocessableEntity},
		{"garbage", http.StatusBadRequest},
		{"forged.token", http.StatusBadRequest},
	} {
		for _, ep := range []string{"lookup", "accept"} {
			if status, _ := call(t, h, alice, "POST", "/api/v1/invites/"+ep, map[string]string{"token": tc.token}); status != tc.want {
				t.Errorf("%s %q: status = %d, want %d", ep, tc.token, status, tc.want)
			}
		}
	}
}

func TestMemberInviteValidationAndPermissions(t *testing.T) {
	h := newHarness(t)
	alice := newClient(t)
	signup(t, h, alice, "a@x.com", "Alice")
	orgID := createOrg(t, h, alice, "Acme")
	path := "/api/v1/orgs/" + orgID + "/members/invite"

	for _, tc := range []struct {
		name string
		body map[string]any
		want int
	}{
		{"malformed email", map[string]any{"email": "not-an-email"}, http.StatusUnprocessableEntity},
		{"unknown permission", map[string]any{"email": "b@x.com", "permissions": []string{"bogus.perm"}}, http.StatusBadRequest},
		{"already a member", map[string]any{"email": "a@x.com"}, http.StatusConflict},
	} {
		if status, _ := call(t, h, alice, "POST", path, tc.body); status != tc.want {
			t.Errorf("%s: status = %d, want %d", tc.name, status, tc.want)
		}
	}

	reader := sessionClient(t, h, "u-reader", orgID, "members.read")
	if status, _ := call(t, h, reader, "POST", path, map[string]any{"email": "b@x.com"}); status != http.StatusForbidden {
		t.Errorf("members.read invite status = %d, want 403", status)
	}
	// members.manage alone can't hand out a role above the caller's own.
	manager := sessionClient(t, h, "u-manager", orgID, "members.manage")
	if status, _ := call(t, h, manager, "POST", path, map[string]any{"email": "b@x.com", "roles": []string{roleID(t, h, orgID, "Developer")}}); status != http.StatusForbidden {
		t.Errorf("escalating invite status = %d, want 403", status)
	}
	if status, _ := call(t, h, alice, "POST", "/api/v1/orgs/other-org/members/invite", map[string]any{"email": "b@x.com"}); status != http.StatusForbidden {
		t.Errorf("other-org invite status = %d, want 403", status)
	}
}

func roleID(t *testing.T, h *harness, orgID, name string) string {
	t.Helper()
	r, err := h.repo.GetRoleByOrgName(context.Background(), orgID, name)
	if err != nil {
		t.Fatalf("role %q: %v", name, err)
	}
	return r.ID
}

// A new invite link replaces the old one: only members.manage may ask, the
// earlier link stops working, and only a pending invite has one.
func TestMemberInviteLinkRotatesToken(t *testing.T) {
	h := newHarness(t)
	alice := newClient(t)
	signup(t, h, alice, "a@x.com", "Alice")
	orgID := createOrg(t, h, alice, "Acme")
	_, body := postInvite(t, h, alice, orgID)
	oldToken := tokenFromInviteURL(t, body)
	invited, err := h.repo.GetMemberByOrgEmail(context.Background(), orgID, "b@x.com")
	if err != nil {
		t.Fatal(err)
	}
	path := "/api/v1/orgs/" + orgID + "/members/" + invited.ID + "/invite-link"

	reader := sessionClient(t, h, "u-reader", orgID, "members.read")
	if status, _ := call(t, h, reader, "POST", path, nil); status != http.StatusForbidden {
		t.Errorf("members.read status = %d, want 403", status)
	}

	status, out := call(t, h, alice, "POST", path, nil)
	if status != http.StatusOK {
		t.Fatalf("invite-link status = %d, body %v", status, out)
	}
	newToken := tokenFromInviteURL(t, out)
	if newToken == oldToken {
		t.Fatal("invite-link returned the old token")
	}
	lookup := func(token string) int {
		status, _ := call(t, h, http.DefaultClient, "POST", "/api/v1/invites/lookup", map[string]string{"token": token})
		return status
	}
	if got := lookup(oldToken); got != http.StatusBadRequest {
		t.Errorf("old token lookup = %d, want 400", got)
	}
	if got := lookup(newToken); got != http.StatusOK {
		t.Errorf("new token lookup = %d, want 200", got)
	}

	aliceUser, _ := h.repo.GetUserByEmail(context.Background(), "a@x.com")
	self, err := h.repo.GetMemberByOrgUser(context.Background(), orgID, aliceUser.ID)
	if err != nil {
		t.Fatal(err)
	}
	if status, _ := call(t, h, alice, "POST", "/api/v1/orgs/"+orgID+"/members/"+self.ID+"/invite-link", nil); status != http.StatusConflict {
		t.Errorf("active member status = %d, want 409", status)
	}
}
