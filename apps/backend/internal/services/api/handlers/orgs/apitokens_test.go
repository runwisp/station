package orgshandlers_test

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/runwisp/station-backend/internal/testutil"

	"github.com/runwisp/station-backend/internal/domain"
)

func (r *fullRepo) InsertAPIToken(_ context.Context, t domain.APIToken) (domain.APIToken, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.apiTokens = append(r.apiTokens, t)
	return t, nil
}
func (r *fullRepo) ListAPITokensByOrg(_ context.Context, orgID string) ([]domain.APIToken, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []domain.APIToken
	for _, t := range r.apiTokens {
		if t.OrgID == orgID {
			out = append(out, t)
		}
	}
	return out, nil
}
func (r *fullRepo) UserOIDCStanding(context.Context, string) (bool, *time.Time, error) {
	return false, nil, nil
}

func (r *fullRepo) GetAPITokenByHash(_ context.Context, hash string) (domain.APIToken, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, t := range r.apiTokens {
		if t.Hash == hash {
			return t, nil
		}
	}
	return domain.APIToken{}, errNotFound
}
func (r *fullRepo) TouchAPITokenLastUsed(context.Context, string, time.Time) error { return nil }
func (r *fullRepo) DeleteAPIToken(_ context.Context, orgID, id string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	for i, t := range r.apiTokens {
		if t.ID == id && t.OrgID == orgID {
			r.apiTokens = append(r.apiTokens[:i], r.apiTokens[i+1:]...)
			return nil
		}
	}
	return errNotFound
}
func (r *fullRepo) DeleteAPITokensByCreator(context.Context, string, string) error { return nil }
func (r *fullRepo) ClearSessionPermissionsForOrg(context.Context, string, string) error {
	return nil
}
func (r *fullRepo) RefreshSessionPermissionsForOrg(context.Context, string, string, []string) error {
	return nil
}
func (r *fullRepo) DeleteAPITokensByOrg(context.Context, string) error { return nil }
func (r *fullRepo) DeleteUser(context.Context, string) error           { return nil }

func createOrg(t *testing.T, h *harness, c *http.Client, name string) string {
	t.Helper()
	res, err := c.Post(h.srv.URL+"/api/v1/orgs", "application/json", strings.NewReader(testutil.MustJSON(t, map[string]string{"name": name})))
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	var out struct {
		Org struct{ ID string } `json:"org"`
	}
	if err := json.NewDecoder(res.Body).Decode(&out); err != nil || out.Org.ID == "" {
		t.Fatalf("create org %q: status %d err %v", name, res.StatusCode, err)
	}
	return out.Org.ID
}

func TestAPITokenBearerEndToEnd(t *testing.T) {
	h := newHarness(t)
	alice := newClient(t)
	signup(t, h, alice, "a@x.com", "Alice")
	otherID := createOrg(t, h, alice, "Other")
	orgID := createOrg(t, h, alice, "Acme") // newest org is the session's active one

	res, err := alice.Post(h.srv.URL+"/api/v1/orgs/"+orgID+"/api-tokens", "application/json",
		strings.NewReader(testutil.MustJSON(t, map[string]any{"name": "ci", "permissions": []string{"members.read"}})))
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("create token status = %d", res.StatusCode)
	}
	var created struct {
		Token  string `json:"token"`
		Record struct{ ID string }
	}
	if err := json.NewDecoder(res.Body).Decode(&created); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(created.Token, "rwapi_") {
		t.Fatalf("token = %q", created.Token)
	}

	// bearer sends the token alone (http.DefaultClient has no cookie jar).
	bearer := func(method, path, body string) int {
		req, _ := http.NewRequest(method, h.srv.URL+path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+created.Token)
		req.Header.Set("Content-Type", "application/json")
		r, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		r.Body.Close()
		return r.StatusCode
	}
	if got := bearer("GET", "/api/v1/orgs/"+orgID+"/members", ""); got != http.StatusOK {
		t.Errorf("token on its org: status = %d, want 200", got)
	}
	if got := bearer("GET", "/api/v1/orgs/"+otherID+"/members", ""); got != http.StatusForbidden {
		t.Errorf("token on another org: status = %d, want 403", got)
	}
	if got := bearer("POST", "/api/v1/orgs/"+orgID+"/api-tokens", `{"name":"x","permissions":["members.read"]}`); got != http.StatusForbidden {
		t.Errorf("token minting a token: status = %d, want 403", got)
	}
	if got := bearer("GET", "/api/v1/me", ""); got != http.StatusForbidden {
		t.Errorf("token on /me: status = %d, want 403", got)
	}

