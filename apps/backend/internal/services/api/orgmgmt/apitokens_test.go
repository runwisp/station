package orgmgmt

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/platform/timex"
)

// Someone else's token is only revoked by a session holding all its
// permissions; one's own always.
func TestAPIToken_RevokeNeedsTokenPermissions(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	owner, _ := f.signupUser("a@x.com", "Alice")
	owner.Permissions = []string{"tasks.*", "org.manage"}
	tok, _, err := f.svc.CreateAPIToken(ctx, owner, "org1", "deploy", []string{"tasks.run.start"}, 0)
	if err != nil {
		t.Fatal(err)
	}
	peer, _ := f.signupUser("b@x.com", "Bob")
	peer.Permissions = []string{"tasks.read", "org.manage.tokens"}
	if err := f.svc.RevokeAPIToken(ctx, peer, "org1", tok.ID); !errors.Is(err, ErrPermissionNotHeld) {
		t.Fatalf("peer revoke err = %v, want ErrPermissionNotHeld", err)
	}
	own, _, _ := f.svc.CreateAPIToken(ctx, peer, "org1", "mine", []string{"tasks.read"}, 0)
	peer.Permissions = []string{"org.manage.tokens"}
	if err := f.svc.RevokeAPIToken(ctx, peer, "org1", own.ID); err != nil {
		t.Fatalf("own revoke: %v", err)
	}
	if err := f.svc.RevokeAPIToken(ctx, owner, "org1", tok.ID); err != nil {
		t.Fatalf("owner revoke: %v", err)
	}
}

func TestAPIToken_CreateAuthenticateRevoke(t *testing.T) {
	f := newFixture(t)
	clock := timex.NewFake()
	f.svc.clock = clock
	ctx := context.Background()
	sess, _ := f.signupUser("a@x.com", "Alice")
	sess.Permissions = []string{"tasks.*", "org.manage"}

	tok, plain, err := f.svc.CreateAPIToken(ctx, sess, "org1", "ci", []string{"tasks.read", "tasks.run"}, 30)
	if err != nil {
		t.Fatalf("CreateAPIToken: %v", err)
	}
	if tok.ExpiresAt == nil || plain == "" || tok.Hash == plain {
		t.Fatalf("bad token record: %+v plain=%q", tok, plain)
	}

	got, ok, err := f.svc.AuthenticateAPIToken(ctx, plain)
	if err != nil || !ok {
		t.Fatalf("Authenticate: ok=%v err=%v", ok, err)
	}
	if got.ActiveOrgID != "org1" || !got.APIToken || got.UserID != sess.UserID ||
		len(got.Permissions) != 2 {
		t.Fatalf("unexpected session: %+v", got)
	}

	// last_used_at is written at most once a minute.
	first := *f.repo.APITokens[tok.ID].LastUsedAt
	clock.Advance(10 * time.Second)
	_, _, _ = f.svc.AuthenticateAPIToken(ctx, plain)
	if !f.repo.APITokens[tok.ID].LastUsedAt.Equal(first) {
		t.Fatal("last_used_at rewritten within the throttle window")
	}
	clock.Advance(2 * time.Minute)
	_, _, _ = f.svc.AuthenticateAPIToken(ctx, plain)
	if f.repo.APITokens[tok.ID].LastUsedAt.Equal(first) {
		t.Fatal("last_used_at not refreshed after the throttle window")
	}

	// Expired.
	clock.Advance(31 * 24 * time.Hour)
	if _, ok, _ := f.svc.AuthenticateAPIToken(ctx, plain); ok {
		t.Fatal("expired token authenticated")
	}

	// Revoked, and revoking from another org is a 404.
	_, plain2, _ := f.svc.CreateAPIToken(ctx, sess, "org1", "forever", []string{"tasks.read"}, 0)
	if _, ok, _ := f.svc.AuthenticateAPIToken(ctx, plain2); !ok {
		t.Fatal("never-expiring token rejected")
	}
	list, _, _, _ := f.svc.ListAPITokens(ctx, "org1", "", 50)
	var id string
	for _, l := range list {
		if l.Name == "forever" {
			id = l.ID
		}
	}
	if err := f.svc.RevokeAPIToken(ctx, sess, "other-org", id); !errors.Is(err, ErrAPITokenNotFound) {
		t.Fatalf("cross-org revoke err = %v", err)
	}
	if err := f.svc.RevokeAPIToken(ctx, sess, "org1", id); err != nil {
		t.Fatalf("revoke: %v", err)
	}
	if _, ok, _ := f.svc.AuthenticateAPIToken(ctx, plain2); ok {
		t.Fatal("revoked token authenticated")
	}
	if _, ok, _ := f.svc.AuthenticateAPIToken(ctx, "rwapi_nonsense"); ok {
		t.Fatal("unknown token authenticated")
	}
}

func TestAPIToken_PermissionSubset(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	sess, _ := f.signupUser("a@x.com", "Alice")
	sess.Permissions = []string{"tasks.read", "tasks.run"}

	if _, _, err := f.svc.CreateAPIToken(ctx, sess, "org1", "ok", []string{"tasks.run"}, 0); err != nil {
		t.Fatalf("subset rejected: %v", err)
	}
	for _, perms := range [][]string{{"tasks.manage"}, {"tasks.run", "org.manage"}, {"*"}, {"tasks.*"}} {
		if _, _, err := f.svc.CreateAPIToken(ctx, sess, "org1", "x", perms, 0); !errors.Is(err, ErrPermissionNotHeld) {
			t.Fatalf("perms %v: err = %v, want ErrPermissionNotHeld", perms, err)
		}
	}
	if _, _, err := f.svc.CreateAPIToken(ctx, sess, "org1", "x", []string{"bogus"}, 0); !errors.Is(err, ErrInvalidPermission) {
		t.Fatalf("invalid perm err = %v", err)
	}
	if _, _, err := f.svc.CreateAPIToken(ctx, sess, "org1", "x", nil, 0); !errors.Is(err, ErrInvalidPermission) {
		t.Fatalf("empty perms err = %v", err)
	}
	sess.APIToken = true
	if _, _, err := f.svc.CreateAPIToken(ctx, sess, "org1", "x", []string{"tasks.run"}, 0); !errors.Is(err, ErrAPITokenCreator) {
		t.Fatalf("token-created token err = %v", err)
	}
}

// With single sign-on on, a linked user's tokens work while the provider's
// last word on them is recent, pause when it refuses or goes quiet, and
// resume once it vouches again. Unlinked users' tokens are unaffected.
func TestAPIToken_PausedWithoutRecentSSO(t *testing.T) {
	f := newFixture(t)
	clock := timex.NewFake()
	f.svc.clock = clock
	f.svc.SetSSOTokenWindow(30 * 24 * time.Hour)
	ctx := context.Background()
	sess, _ := f.signupUser("a@x.com", "Alice")
	sess.Permissions = []string{"tasks.*"}
	_, plain, err := f.svc.CreateAPIToken(ctx, sess, "org1", "ci", []string{"tasks.read"}, 0)
	if err != nil {
		t.Fatal(err)
	}
	works := func() (bool, error) {
		_, ok, err := f.svc.AuthenticateAPIToken(ctx, plain)
		return ok, err
	}
	if ok, err := works(); !ok || err != nil {
		t.Fatalf("unlinked user's token: ok=%v err=%v", ok, err)
	}

	vouched := clock.Now()
	f.repo.Lock()
	f.repo.OIDCCheckedAt = map[string]*time.Time{sess.UserID: &vouched}
	f.repo.Unlock()
	clock.Advance(29 * 24 * time.Hour)
	if ok, err := works(); !ok || err != nil {
		t.Fatalf("recently vouched: ok=%v err=%v", ok, err)
	}
	clock.Advance(2 * 24 * time.Hour)
	if _, err := works(); !errors.Is(err, core.ErrAPITokenPaused) {
		t.Fatalf("31 days without the provider: err=%v, want paused", err)
	}

	f.repo.Lock()
	f.repo.OIDCCheckedAt[sess.UserID] = nil // the provider refused
	f.repo.Unlock()
	if _, err := works(); !errors.Is(err, core.ErrAPITokenPaused) {
		t.Fatalf("refused: err=%v, want paused", err)
	}
	now := clock.Now()
	f.repo.Lock()
	f.repo.OIDCCheckedAt[sess.UserID] = &now // signed in again
	f.repo.Unlock()
	if ok, err := works(); !ok || err != nil {
		t.Fatalf("after signing in again: ok=%v err=%v", ok, err)
	}
}
