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
	"github.com/runwisp/station-backend/internal/testutil"
)

// helpers

func newSvc(t *testing.T, dashURL string) (*Service, *fakeRepo, *fakeSender, *testutil.Sessions, timex.Clock) {
	t.Helper()
	return newSvcWithAccess(t, dashURL, AccessPolicy{
		RequireEmailVerification: dashURL != "",
		SignupMode:               config.SignupOpen,
		SMTPEnabled:              dashURL != "",
	})
}

func newSvcWithAccess(t *testing.T, dashURL string, access AccessPolicy) (*Service, *fakeRepo, *fakeSender, *testutil.Sessions, timex.Clock) {
	t.Helper()
	repo := newFakeRepo()
	sender := &fakeSender{}
	sessions := testutil.NewSessions(nil)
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

	res, err := svc.Login(context.Background(), "A@B.C", "hunter2!", "", "9.9.9.9", "ua/2", "")
	if err != nil {
		t.Fatalf("login: %v", err)
	}
	if _, ok := sessions.All()[res.SessionID]; !ok {
		t.Error("login session missing")
	}
}

// Both failure paths must return the same opaque error. The user-missing path
// also spends a bcrypt compare (password.Dummy) so it can't be told apart from
// a wrong password by timing: see password.dummyHash.
func TestLoginInvalidCredentials(t *testing.T) {
	svc, _, _, _, _ := newSvc(t, "")
	_, _ = svc.Signup(context.Background(), "a@b.c", "hunter2!", "A", "", "", "", testSetup)

	if _, err := svc.Login(context.Background(), "a@b.c", "wrong", "", "", "", ""); !errors.Is(err, ErrInvalidCredentials) {
		t.Errorf("wrong password err = %v", err)
	}
	if _, err := svc.Login(context.Background(), "missing@x.y", "hunter2!", "", "", "", ""); !errors.Is(err, ErrInvalidCredentials) {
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
			_, _ = svc.Login(context.Background(), email, "wrong", "", "", "", "")
		}
		if _, err := svc.Login(context.Background(), email, "hunter2!", "", "", "", ""); !errors.Is(err, password.ErrTooManyAttempts) {
			t.Errorf("%s: err = %v, want ErrTooManyAttempts", email, err)
		}
	}
	if _, err := svc.Login(context.Background(), "other@x.y", "x", "", "", "", ""); !errors.Is(err, ErrInvalidCredentials) {
		t.Errorf("other address err = %v, want ErrInvalidCredentials", err)
	}
}

// A browser that signed in before keeps signing in while strangers have the
// address throttled; its token is no good for another address.
func TestLoginDeviceSkipsAddressThrottle(t *testing.T) {
	svc, _, _, _, _ := newSvc(t, "")
	svc.SetPasswordLimiter(memstate.NewRateLimiter(nil))
	ctx := context.Background()
	_, _ = svc.Signup(ctx, "a@b.c", "hunter2!", "A", "", "", "", testSetup)
	_, _ = svc.Signup(ctx, "d@e.f", "hunter2!", "D", "", "", "", "")
	res, err := svc.Login(ctx, "a@b.c", "hunter2!", "", "", "", "")
	if err != nil || res.Device == "" {
		t.Fatalf("login: device %q, err %v", res.Device, err)
	}
	for _, email := range []string{"a@b.c", "d@e.f"} {
		for range password.MaxAttempts {
			_, _ = svc.Login(ctx, email, "wrong", "", "", "", "")
		}
	}
	if _, err := svc.Login(ctx, "a@b.c", "hunter2!", "", "", "", res.Device); err != nil {
		t.Errorf("own device: err = %v", err)
	}
	if _, err := svc.Login(ctx, "d@e.f", "hunter2!", "", "", "", res.Device); !errors.Is(err, password.ErrTooManyAttempts) {
		t.Errorf("other address: err = %v, want ErrTooManyAttempts", err)
	}
	if _, err := svc.Login(ctx, "a@b.c", "hunter2!", "", "", "", res.Device+"x"); !errors.Is(err, password.ErrTooManyAttempts) {
		t.Errorf("forged token: err = %v, want ErrTooManyAttempts", err)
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
	repo.Orgs["org1"] = domain.Organization{ID: "org1", Name: "Acme", Status: domain.OrgActive}
	repo.Orgs["org2"] = domain.Organization{ID: "org2", Name: "Beta", Status: domain.OrgActive}
	repo.Members["m1"] = domain.Member{ID: "m1", OrgID: "org1", UserID: &signup.User.ID, Status: domain.MemberActive}
	repo.Members["m2"] = domain.Member{ID: "m2", OrgID: "org2", UserID: &signup.User.ID, Status: domain.MemberActive}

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

	repo.Orgs["org1"] = domain.Organization{ID: "org1", Name: "Acme", Status: domain.OrgActive}
	repo.Roles["r1"] = domain.Role{ID: "r1", OrgID: "org1", Permissions: []string{"tasks.read"}}
	repo.Members["m1"] = domain.Member{
		ID:     "m1",
		OrgID:  "org1",
		UserID: &signup.User.ID,
		Roles:  []string{"r1"},
		Status: domain.MemberActive,
	}

	sess := sessions.All()[signup.SessionID]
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

// The next sign-in opens the org the user last switched to, unless it was
// deleted; a deleted first org is skipped too.
func TestSignInOpensLastActiveOrg(t *testing.T) {
	svc, repo, _, sessions, _ := newSvc(t, "")
	signup, _ := svc.Signup(context.Background(), "a@b.c", "hunter2!", "A", "", "", "", testSetup)
	uid := signup.User.ID
	for _, id := range []string{"org1", "org2"} {
		repo.Orgs[id] = domain.Organization{ID: id, Status: domain.OrgActive}
		repo.Members["m-"+id] = domain.Member{ID: "m-" + id, OrgID: id, UserID: &uid, Status: domain.MemberActive}
	}
	login := func() string {
		t.Helper()
		res, err := svc.Login(context.Background(), "a@b.c", "hunter2!", "", "", "", "")
		if err != nil {
			t.Fatal(err)
		}
		return sessions.All()[res.SessionID].ActiveOrgID
	}
	if got := login(); got != "org1" {
		t.Fatalf("first sign-in opened %q", got)
	}
	if err := repo.SetUserLastActiveOrg(context.Background(), uid, "org2"); err != nil {
		t.Fatal(err)
	}
	if got := login(); got != "org2" {
		t.Fatalf("sign-in after switching opened %q, want org2", got)
	}
	repo.Orgs["org2"] = domain.Organization{ID: "org2", Status: domain.OrgDeleted}
	if got := login(); got != "org1" {
		t.Fatalf("sign-in opened deleted org %q", got)
	}
}

func TestResolvePermissionsDeduplicates(t *testing.T) {
	m := domain.Member{Permissions: []string{"a", "b"}, Roles: []string{"r1", "r2"}}
	roles := []domain.Role{
		{ID: "r1", Permissions: []string{"b", "c"}},
		{ID: "r2", Permissions: []string{"d"}},
	}
	got := rbac.ResolvePermissions(m, roles)
	want := []string{"a", "b", "c", "d"}
	if len(got) != len(want) {
		t.Fatalf("got %v want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("got %v want %v", got, want)
		}
	}
}

func TestAccessConfigResolve(t *testing.T) {
	cases := []struct {
		name        string
		ac          config.AccessConfig
		smtpEnabled bool
		wantVerify  bool
		wantMode    config.SignupMode
		wantErr     bool
	}{
		{"auto+no-smtp", config.AccessConfig{RequireEmailVerification: "auto", SignupMode: "auto"}, false, false, config.SignupInviteOnly, false},
		{"auto+smtp", config.AccessConfig{RequireEmailVerification: "auto", SignupMode: "auto"}, true, true, config.SignupInviteOnly, false},
		{"empty+smtp", config.AccessConfig{}, true, true, config.SignupInviteOnly, false},
		{"hard-error", config.AccessConfig{RequireEmailVerification: "true", SignupMode: "auto"}, false, false, "", true},
		{"explicit-false+open", config.AccessConfig{RequireEmailVerification: "false", SignupMode: "open"}, false, false, config.SignupOpen, false},
		{"disabled", config.AccessConfig{RequireEmailVerification: "false", SignupMode: "disabled"}, false, false, config.SignupDisabled, false},
		{"bad-mode", config.AccessConfig{RequireEmailVerification: "auto", SignupMode: "bogus"}, true, false, "", true},
		{"bad-verify", config.AccessConfig{RequireEmailVerification: "maybe", SignupMode: "auto"}, true, false, "", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gotVerify, gotMode, err := tc.ac.Resolve(tc.smtpEnabled)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("want error, got nil")
				}
				return
			}
			if err != nil {
				t.Fatalf("Resolve: %v", err)
			}
			if gotVerify != tc.wantVerify {
				t.Errorf("verify = %v want %v", gotVerify, tc.wantVerify)
			}
			if gotMode != tc.wantMode {
				t.Errorf("mode = %q want %q", gotMode, tc.wantMode)
			}
		})
	}
}

func TestUpdateProfile(t *testing.T) {
	svc, repo, sender, _, _ := newSvc(t, "http://dash.local")
	ctx := context.Background()
	res, err := svc.Signup(ctx, "alice@example.com", "hunter2!", "Alice", "", "", "", testSetup)
	if err != nil {
		t.Fatalf("signup: %v", err)
	}
	if _, err := svc.Signup(ctx, "bob@example.com", "hunter2!", "Bob", "", "", "", testSetup); err != nil {
		t.Fatalf("signup bob: %v", err)
	}
	sess := core.Session{ID: res.SessionID, UserID: res.User.ID}
	now := time.Now()
	u := repo.Users[res.User.ID]
	u.EmailVerifiedAt = &now
	repo.Users[res.User.ID] = u

	// Name + gravatar need no password.
	got, err := svc.UpdateProfile(ctx, sess, "  Alice B  ", "alice@example.com", true, "")
	if err != nil {
		t.Fatalf("rename: %v", err)
	}
	if got.Name != "Alice B" || got.Image == nil || *got.Image != gravatarURL("alice@example.com") || got.EmailVerifiedAt == nil {
		t.Errorf("rename result = %+v", got)
	}

	// An email change needs the right password and a free address.
	if _, err := svc.UpdateProfile(ctx, sess, "Alice", "new@example.com", true, ""); !errors.Is(err, ErrInvalidCredentials) {
		t.Errorf("no password: err = %v, want ErrInvalidCredentials", err)
	}
	if _, err := svc.UpdateProfile(ctx, sess, "Alice", "new@example.com", true, "wrong"); !errors.Is(err, ErrInvalidCredentials) {
		t.Errorf("wrong password: err = %v, want ErrInvalidCredentials", err)
	}
	if _, err := svc.UpdateProfile(ctx, sess, "Alice", "Bob@Example.com", true, "hunter2!"); !errors.Is(err, ErrEmailTaken) {
		t.Errorf("taken email: err = %v, want ErrEmailTaken", err)
	}

	sends := sender.verifyCalls
	got, err = svc.UpdateProfile(ctx, sess, "Alice", "New@Example.com", true, "hunter2!")
	if err != nil {
		t.Fatalf("email change: %v", err)
	}
	// The verified address stays until the new one's link is opened.
	if got.Email != "alice@example.com" || got.PendingEmail != "new@example.com" || got.EmailVerifiedAt == nil || *got.Image != gravatarURL("alice@example.com") {
		t.Errorf("email change result = %+v", got)
	}
	if sender.verifyCalls != sends+1 {
		t.Errorf("verification emails = %d, want %d", sender.verifyCalls, sends+1)
	}

	got, err = svc.UpdateProfile(ctx, sess, "Alice", "new@example.com", false, "")
	if err != nil || got.Image != nil || got.PendingEmail != "new@example.com" || sender.verifyCalls != sends+1 {
		t.Errorf("gravatar off: %+v, err = %v, mails = %d", got, err, sender.verifyCalls)
	}
}

// A deleted org says so only to its members: anyone else gets the same
// answer as for an org that never existed.
func TestDeletedOrgIsGoneOnlyToMembers(t *testing.T) {
	svc, repo, _, _, _ := newSvc(t, "http://dash.local")
	repo.Orgs["dead"] = domain.Organization{ID: "dead", Status: domain.OrgDeleted}
	member := "u-member"
	repo.Members["m1"] = domain.Member{ID: "m1", OrgID: "dead", UserID: &member, Status: domain.MemberActive}

	if _, _, err := svc.MemberPermissions(context.Background(), member, "dead"); !errors.Is(err, core.ErrOrgDeleted) {
		t.Fatalf("member: err = %v, want ErrOrgDeleted", err)
	}
	_, isMember, err := svc.MemberPermissions(context.Background(), "u-stranger", "dead")
	if err != nil || isMember {
		t.Fatalf("stranger: member=%v err=%v, want not a member and no error", isMember, err)
	}
}
