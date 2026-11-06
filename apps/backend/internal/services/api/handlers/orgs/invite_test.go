package orgshandlers_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/runwisp/station-backend/internal/testutil"

	"github.com/runwisp/station-backend/internal/auth/magiclink"
	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/domain"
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
	for _, v := range h.repo.verifications {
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
	h.sessions.mu.Lock()
	h.sessions.byID[id] = core.Session{ID: id, UserID: userID, ActiveOrgID: orgID, Permissions: perms, ExpiresAt: time.Now().Add(time.Hour)}
	h.sessions.mu.Unlock()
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

