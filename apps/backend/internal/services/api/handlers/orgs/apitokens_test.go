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
func (r *fullRepo) GetAPIToken(_ context.Context, orgID, id string) (domain.APIToken, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, t := range r.apiTokens {
		if t.ID == id && t.OrgID == orgID {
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

	// Revoke: the token stops working.
	req, _ := http.NewRequest("DELETE", h.srv.URL+"/api/v1/orgs/"+orgID+"/api-tokens/"+created.Record.ID, nil)
	del, err := alice.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	del.Body.Close()
	if del.StatusCode != http.StatusNoContent {
		t.Fatalf("revoke status = %d", del.StatusCode)
	}
	if got := bearer("GET", "/api/v1/orgs/"+orgID+"/members", ""); got != http.StatusUnauthorized {
		t.Errorf("revoked token: status = %d, want 401", got)
	}
}

func TestAPITokenListAndValidation(t *testing.T) {
	h := newHarness(t)
	alice := newClient(t)
	signup(t, h, alice, "a@x.com", "Alice")
	orgID := createOrg(t, h, alice, "Acme")
	base := "/api/v1/orgs/" + orgID + "/api-tokens"

	status, out := call(t, h, alice, "POST", base, map[string]any{"name": "ci", "permissions": []string{"tasks.read"}, "expiresInDays": 30})
	rec, _ := out["record"].(map[string]any)
	if status != http.StatusOK || rec["expiresAt"] == nil {
		t.Fatalf("create: status %d body %v", status, out)
	}
	status, out = call(t, h, alice, "GET", base, nil)
	tokens, _ := out["tokens"].([]any)
	if status != http.StatusOK || len(tokens) != 1 {
		t.Fatalf("list: status %d body %v", status, out)
	}
	if first, _ := tokens[0].(map[string]any); first["name"] != "ci" || first["token"] != nil {
		t.Errorf("listed token = %v (plaintext must never be listed)", first)
	}

	for _, tc := range []struct {
		name string
		body map[string]any
		want int
	}{
		{"empty name", map[string]any{"name": "", "permissions": []string{"tasks.read"}}, http.StatusUnprocessableEntity},
		{"no permissions", map[string]any{"name": "x", "permissions": []string{}}, http.StatusUnprocessableEntity},
		{"expiry too long", map[string]any{"name": "x", "permissions": []string{"tasks.read"}, "expiresInDays": 9999}, http.StatusUnprocessableEntity},
		{"unknown permission", map[string]any{"name": "x", "permissions": []string{"bogus.perm"}}, http.StatusBadRequest},
	} {
		if status, _ := call(t, h, alice, "POST", base, tc.body); status != tc.want {
			t.Errorf("%s: status = %d, want %d", tc.name, status, tc.want)
		}
	}
	if status, _ := call(t, h, alice, "DELETE", base+"/missing", nil); status != http.StatusNotFound {
		t.Errorf("revoke missing token status = %d, want 404", status)
	}
}

func TestAPITokenPermissions(t *testing.T) {
	h := newHarness(t)
	alice := newClient(t)
	signup(t, h, alice, "a@x.com", "Alice")
	orgID := createOrg(t, h, alice, "Acme")
	base := "/api/v1/orgs/" + orgID + "/api-tokens"
	body := map[string]any{"name": "ci", "permissions": []string{"tasks.read"}}

	reader := sessionClient(t, h, "u-reader", orgID, "members.read", "tasks.read")
	if status, _ := call(t, h, reader, "GET", base, nil); status != http.StatusForbidden {
		t.Errorf("list without org.manage status = %d, want 403", status)
	}
	if status, _ := call(t, h, reader, "POST", base, body); status != http.StatusForbidden {
		t.Errorf("create without org.manage status = %d, want 403", status)
	}

	// A token can't out-rank its creator.
	manager := sessionClient(t, h, "u-manager", orgID, "org.manage")
	if status, _ := call(t, h, manager, "POST", base, body); status != http.StatusForbidden {
		t.Errorf("create with unheld permission status = %d, want 403", status)
	}

	if status, _ := call(t, h, http.DefaultClient, "GET", base, nil); status != http.StatusUnauthorized {
		t.Errorf("anonymous list status = %d, want 401", status)
	}
}

func (r *fullRepo) ListAPITokenPage(ctx context.Context, orgID, after string, limit int) ([]domain.APIToken, error) {
	all, _ := r.ListAPITokensByOrg(ctx, orgID)
	slices.SortFunc(all, func(a, b domain.APIToken) int { return strings.Compare(b.ID, a.ID) })
	var out []domain.APIToken
	for _, t := range all {
		if (after == "" || t.ID < after) && len(out) < limit {
			out = append(out, t)
		}
	}
	return out, nil
}
func (r *fullRepo) CountAPITokens(ctx context.Context, orgID string, limit int) (int, error) {
	rows, err := r.ListAPITokenPage(ctx, orgID, "", limit)
	return len(rows), err
}
func (r *fullRepo) CountLiveAPITokens(ctx context.Context, orgID string, now time.Time, limit int) (int, error) {
	all, _ := r.ListAPITokensByOrg(ctx, orgID)
	n := 0
	for _, t := range all {
		if (t.ExpiresAt == nil || t.ExpiresAt.After(now)) && n < limit {
			n++
		}
	}
	return n, nil
}
func (r *fullRepo) ListAPITokensByCreator(ctx context.Context, orgID, userID string) ([]domain.APIToken, error) {
	all, _ := r.ListAPITokensByOrg(ctx, orgID)
	var out []domain.APIToken
	for _, t := range all {
		if t.CreatedBy == userID {
			out = append(out, t)
		}
	}
	return out, nil
}
func (r *fullRepo) DeleteExpiredAPITokens(_ context.Context, orgID string, now time.Time) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.apiTokens = slices.DeleteFunc(r.apiTokens, func(t domain.APIToken) bool {
		return t.OrgID == orgID && t.ExpiresAt != nil && !t.ExpiresAt.After(now)
	})
	return nil
}
