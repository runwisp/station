package middleware

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humachi"
	"github.com/go-chi/chi/v5"

	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/testutil"
)

// fakeOrgPerms: user1 holds everything in orgA, tasks.read in orgB, and
// nothing elsewhere.
type fakeOrgPerms struct{}

func (fakeOrgPerms) MemberPermissions(_ context.Context, userID, orgID string) ([]string, bool, error) {
	switch {
	case userID == "user1" && orgID == "orgA":
		return []string{"*"}, true, nil
	case userID == "user1" && orgID == "orgB":
		return []string{"tasks.read"}, true, nil
	}
	return nil, false, nil
}

// Two tabs on two orgs share one cookie: a request for an org other than the
// session's active one is authorized by membership there, with that org's
// permissions, instead of being refused as a mismatch.
func TestPermissionsAuthorizesByPathOrg(t *testing.T) {
	sess := testSession()
	sess.ActiveOrgID = "orgA"
	sess.Permissions = []string{"*"}

	mux := chi.NewRouter()
	mux.Use(Auth(testutil.NewSessions(map[string]core.Session{"cookie": sess}), testCfg()))
	api := humachi.New(mux, huma.DefaultConfig("t", "1"))
	api.UseMiddleware(Permissions(api, nil, nil, fakeOrgPerms{}))
	type out struct{ Body struct{} }
	for _, perm := range []string{"tasks.read", "tasks.write"} {
		huma.Register(api, huma.Operation{
			OperationID: perm, Method: http.MethodGet, Path: "/orgs/{orgId}/" + perm,
			Metadata: map[string]any{MetaPermissions: []string{perm}},
		}, func(context.Context, *struct {
			OrgID string `path:"orgId"`
		}) (*out, error) {
			return &out{}, nil
		})
	}

	for path, want := range map[string]int{
		"/orgs/orgA/tasks.write": 200, // active org
		"/orgs/orgB/tasks.read":  200, // another org the user belongs to
		"/orgs/orgB/tasks.write": 403, // ...with that org's permissions, not orgA's
		"/orgs/orgC/tasks.read":  403, // not a member
	} {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.AddCookie(&http.Cookie{Name: "runwisp_session", Value: "cookie"})
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		if rec.Code != want {
			t.Errorf("%s: status=%d want %d", path, rec.Code, want)
		}
	}
}

// The session's cached permissions are a snapshot a racing sign-in or org
// switch can write back after the user was removed: the membership is what
// counts, the active org's too. An API token keeps only the grants its
// creator still holds there.
func TestForOrgReadsMembershipEveryRequest(t *testing.T) {
	ctx := context.Background()
	removed := core.Session{UserID: "user2", ActiveOrgID: "orgA", Permissions: []string{"*"}}
	if _, err := ForOrg(ctx, fakeOrgPerms{}, removed, "orgA"); err != ErrNotMember {
		t.Fatalf("removed member's cached active org: err = %v, want ErrNotMember", err)
	}
	token := core.Session{UserID: "user1", ActiveOrgID: "orgB", APIToken: true, Permissions: []string{"tasks.read", "tasks.write"}}
	got, err := ForOrg(ctx, fakeOrgPerms{}, token, "orgB")
	if err != nil || len(got.Permissions) != 1 || got.Permissions[0] != "tasks.read" {
		t.Fatalf("token = %v, %v; want only tasks.read", got.Permissions, err)
	}
	if _, err := ForOrg(ctx, fakeOrgPerms{}, token, "orgA"); err != ErrNotMember {
		t.Fatalf("token outside its org: err = %v, want ErrNotMember", err)
	}
	orphan := core.Session{UserID: "user2", ActiveOrgID: "orgA", APIToken: true, Permissions: []string{"tasks.read"}}
	if _, err := ForOrg(ctx, fakeOrgPerms{}, orphan, "orgA"); err != ErrNotMember {
		t.Fatalf("removed creator's token: err = %v, want ErrNotMember", err)
	}
}

// A session whose membership can't be confirmed must not reach the streams
// with its cached active org and permissions: a removed member's session
// can still name the org they were in.
func TestOrgScopeDropsSessionItCantNarrow(t *testing.T) {
	removed := core.Session{UserID: "user2", ActiveOrgID: "orgA", Permissions: []string{"*"}}
	var got bool
	h := OrgScope(fakeOrgPerms{}, func(*http.Request) string { return "orgA" })(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		_, got = SessionFromContext(r.Context())
	}))
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	h.ServeHTTP(httptest.NewRecorder(), req.WithContext(WithSession(req.Context(), removed)))
	if got {
		t.Fatal("removed member's session reached the stream")
	}
}
