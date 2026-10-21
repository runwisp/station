package authsvc

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/runwisp/station-backend/internal/auth/password"
	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/platform/config"
	"github.com/runwisp/station-backend/internal/platform/dashurl"
	"github.com/runwisp/station-backend/internal/platform/memstate"
	"github.com/runwisp/station-backend/internal/platform/timex"
	"github.com/runwisp/station-backend/internal/rbac"
)

// helpers

func newSvc(t *testing.T, dashURL string) (*Service, *fakeRepo, *fakeSender, *fakeSessions, timex.Clock) {
	t.Helper()
	return newSvcWithAccess(t, dashURL, AccessPolicy{
		RequireEmailVerification: dashURL != "",
		SignupMode:               config.SignupOpen,
		SMTPEnabled:              dashURL != "",
	})
}

func newSvcWithAccess(t *testing.T, dashURL string, access AccessPolicy) (*Service, *fakeRepo, *fakeSender, *fakeSessions, timex.Clock) {
	t.Helper()
	repo := newFakeRepo()
	sender := &fakeSender{}
	sessions := newFakeSessions()
	clock := timex.System()
	cfg := config.AuthConfig{SecretKey: "test", CookieName: "runwisp_session"}
	svc := New(repo, sessions, sender, clock, cfg, dashurl.New(dashURL, nil, nil), access)
	svc.setupToken = testSetup
	return svc, repo, sender, sessions, clock
}

// testSetup is the setup token every test service starts with, as if pinned
// by RUNWISP_SETUP_TOKEN: the first account needs it in every signup mode.
const testSetup = "test-setup"

func TestLoginSuccess(t *testing.T) {
	svc, _, _, sessions, _ := newSvc(t, "")
	_, err := svc.Signup(context.Background(), "a@b.c", "hunter2!", "A", "", "", "", testSetup)
	if err != nil {
		t.Fatalf("signup: %v", err)
	}

	res, err := svc.Login(context.Background(), "A@B.C", "hunter2!", "9.9.9.9", "ua/2")
	if err != nil {
		t.Fatalf("login: %v", err)
	}
	if _, ok := sessions.byID[res.SessionID]; !ok {
		t.Error("login session missing")
	}
}

// Both failure paths must return the same opaque error. The user-missing path
// also spends a bcrypt compare (password.Dummy) so it can't be told apart from
// a wrong password by timing: see password.dummyHash.
func TestLoginInvalidCredentials(t *testing.T) {
	svc, _, _, _, _ := newSvc(t, "")
	_, _ = svc.Signup(context.Background(), "a@b.c", "hunter2!", "A", "", "", "", testSetup)

	if _, err := svc.Login(context.Background(), "a@b.c", "wrong", "", ""); !errors.Is(err, ErrInvalidCredentials) {
		t.Errorf("wrong password err = %v", err)
	}
	if _, err := svc.Login(context.Background(), "missing@x.y", "hunter2!", "", ""); !errors.Is(err, ErrInvalidCredentials) {
		t.Errorf("missing user err = %v", err)
	}
}

// Sign-in counts attempts per address, known or not, so guessing one
// account's password is capped and a 429 doesn't reveal which addresses exist.
func TestLoginThrottledPerAddress(t *testing.T) {
	svc, _, _, _, _ := newSvc(t, "")
	svc.SetPasswordLimiter(memstate.NewRateLimiter(nil))
	_, _ = svc.Signup(context.Background(), "a@b.c", "hunter2!", "A", "", "", "", testSetup)

	for _, email := range []string{"A@b.c", "missing@x.y"} {
		for range password.MaxAttempts {
			_, _ = svc.Login(context.Background(), email, "wrong", "", "")
		}
		if _, err := svc.Login(context.Background(), email, "hunter2!", "", ""); !errors.Is(err, password.ErrTooManyAttempts) {
			t.Errorf("%s: err = %v, want ErrTooManyAttempts", email, err)
		}
	}
	if _, err := svc.Login(context.Background(), "other@x.y", "x", "", ""); !errors.Is(err, ErrInvalidCredentials) {
		t.Errorf("other address err = %v, want ErrInvalidCredentials", err)
	}
}

// Me names the session's active org while the user is a member there, and
// the user's orgs page by name with a substring search.
func TestMeReturnsActiveOrgAndPermsFromSession(t *testing.T) {
	svc, repo, _, _, _ := newSvc(t, "")

	signup, err := svc.Signup(context.Background(), "a@b.c", "hunter2!", "A", "", "", "", testSetup)
	if err != nil {
		t.Fatalf("signup: %v", err)
	}

	// Seed an org + active membership so /me returns it.
	repo.orgs["org1"] = domain.Organization{ID: "org1", Name: "Acme"}
	repo.orgs["org2"] = domain.Organization{ID: "org2", Name: "Beta"}
	repo.members[signup.User.ID] = []domain.Member{
		{ID: "m1", OrgID: "org1", UserID: &signup.User.ID, Status: domain.MemberActive},
		{ID: "m2", OrgID: "org2", UserID: &signup.User.ID, Status: domain.MemberActive},
	}

	sess := core.Session{ID: signup.SessionID, UserID: signup.User.ID, ActiveOrgID: "org1", Permissions: []string{"tasks.read"}}
	me, err := svc.Me(context.Background(), sess)
	if err != nil {
		t.Fatalf("me: %v", err)
	}
	if me.ActiveOrg == nil || me.ActiveOrg.Name != "Acme" {
		t.Errorf("active org = %+v", me.ActiveOrg)
	}
	orgs, more, total, err := svc.ListMyOrgs(context.Background(), sess, "", "", "", 1)
	if err != nil || len(orgs) != 1 || orgs[0].ID != "org1" || !more || total == nil || *total != 2 {
		t.Errorf("first org page = %+v, more %v, total %v, %v", orgs, more, total, err)
	}
	if orgs, _, _, _ := svc.ListMyOrgs(context.Background(), sess, "BET", "", "", 5); len(orgs) != 1 || orgs[0].ID != "org2" {
		t.Errorf("search = %+v", orgs)
	}
	sess.ActiveOrgID = "gone"
	if me, _ := svc.Me(context.Background(), sess); me.ActiveOrg != nil {
		t.Errorf("active org outside membership = %+v", me.ActiveOrg)
	}
	if len(me.Permissions) != 1 || me.Permissions[0] != "tasks.read" {
		t.Errorf("perms = %v", me.Permissions)
	}
}

func TestSetActiveOrgChecksMembership(t *testing.T) {
	svc, repo, _, sessions, _ := newSvc(t, "")
	signup, _ := svc.Signup(context.Background(), "a@b.c", "hunter2!", "A", "", "", "", testSetup)

	repo.orgs["org1"] = domain.Organization{ID: "org1", Name: "Acme"}
	repo.rolesByOrg["org1"] = []domain.Role{{ID: "r1", OrgID: "org1", Permissions: []string{"tasks.read"}}}
	repo.members[signup.User.ID] = []domain.Member{{
		ID:     "m1",
		OrgID:  "org1",
		UserID: &signup.User.ID,
		Roles:  []string{"r1"},
		Status: domain.MemberActive,
	}}

	sess := sessions.byID[signup.SessionID]
	me, err := svc.SetActiveOrg(context.Background(), sess, "org1")
	if err != nil {
		t.Fatalf("set active org: %v", err)
	}
	if me.ActiveOrg == nil || me.ActiveOrg.ID != "org1" {
		t.Errorf("active org = %+v", me.ActiveOrg)
	}
	if len(me.Permissions) != 1 || me.Permissions[0] != "tasks.read" {
		t.Errorf("perms = %v", me.Permissions)
	}

	// non-member org rejected
	if _, err := svc.SetActiveOrg(context.Background(), sess, "org2"); !errors.Is(err, ErrNotMember) {
		t.Errorf("err = %v, want ErrNotMember", err)
	}
}

