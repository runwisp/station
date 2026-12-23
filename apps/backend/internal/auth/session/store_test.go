package session

import (
	"context"
	"testing"
	"time"

	"github.com/runwisp/station-backend/internal/db/dbtest"
	platformsqlc "github.com/runwisp/station-backend/internal/db/platform/sqlc"
	"github.com/runwisp/station-backend/internal/domain"
)

func TestMain(m *testing.M) { dbtest.Main(m) }

func newDBStore(t *testing.T) (*DBStore, *fakeClock) {
	t.Helper()
	db := dbtest.Platform(t)
	// sessions.user_id references users.
	for _, id := range []string{"user1", "u"} {
		if _, err := db.ExecContext(t.Context(), `INSERT INTO users (id, name, email) VALUES ($1, $1, $1)`, id); err != nil {
			t.Fatal(err)
		}
	}
	clk := &fakeClock{t: time.Unix(1_700_000_000, 0).UTC()}
	s := NewDBStore(platformsqlc.New(db), clk.now)
	return s, clk
}

type fakeClock struct{ t time.Time }

func (c *fakeClock) now() time.Time          { return c.t }
func (c *fakeClock) advance(d time.Duration) { c.t = c.t.Add(d) }

func TestDBSessionCreateLookup(t *testing.T) {
	ctx := context.Background()
	s, _ := newDBStore(t)
	user := domain.User{ID: "user1"}

	token, err := s.Create(ctx, user, "org1", "1.2.3.4", "agent", []string{"task:read"})
	if err != nil {
		t.Fatal(err)
	}
	sess, ok, err := s.Lookup(ctx, token)
	if err != nil || !ok {
		t.Fatalf("lookup = %v %v", ok, err)
	}
	if sess.UserID != "user1" || sess.ActiveOrgID != "org1" || sess.IP != "1.2.3.4" {
		t.Fatalf("session fields = %+v", sess)
	}
	if len(sess.Permissions) != 1 || sess.Permissions[0] != "task:read" {
		t.Fatalf("perms = %v", sess.Permissions)
	}
	if sess.ID != token {
		t.Fatalf("session id should be the cookie token")
	}
}

func TestDBSessionExpiry(t *testing.T) {
	ctx := context.Background()
	s, clk := newDBStore(t)
	token, _ := s.Create(ctx, domain.User{ID: "u"}, "", "", "", nil)
	clk.advance(TTL + time.Hour)
	if _, ok, _ := s.Lookup(ctx, token); ok {
		t.Fatal("expired session should not resolve")
	}
}

// TestDBSessionTouchThrottled: lookups within TouchEvery of the last touch
// write nothing; the first one past it slides the stored expiry.
func TestDBSessionTouchThrottled(t *testing.T) {
	ctx := context.Background()
	s, clk := newDBStore(t)
	token, _ := s.Create(ctx, domain.User{ID: "u"}, "", "", "", nil)
	userID, digest, _ := ParseToken(token)
	stored := func() (updated, expires int64) {
		t.Helper()
		rows, err := s.q.GetSession(ctx, platformsqlc.GetSessionParams{ID: digest, UserID: userID})
		if err != nil || len(rows) != 1 {
			t.Fatalf("get session: %v %d", err, len(rows))
		}
		return rows[0].UpdatedAt, rows[0].ExpiresAt
	}
	created, createdExp := stored()

	clk.advance(TouchEvery - time.Minute)
	sess, ok, _ := s.Lookup(ctx, token)
	if !ok {
		t.Fatal("lookup failed")
	}
	if u, e := stored(); u != created || e != createdExp {
		t.Fatalf("lookup inside TouchEvery wrote the row (updated %d->%d)", created, u)
	}
	if sess.ExpiresAt.UnixMilli() != createdExp {
		t.Errorf("unthrottled ExpiresAt = %v, want the stored expiry", sess.ExpiresAt)
	}

	clk.advance(2 * time.Minute)
	if _, ok, _ := s.Lookup(ctx, token); !ok {
		t.Fatal("lookup failed")
	}
	if u, e := stored(); u != clk.t.UnixMilli() || e != clk.t.Add(TTL).UnixMilli() {
		t.Fatalf("lookup past TouchEvery: updated %d expires %d, want a fresh touch", u, e)
	}
}

func TestDBSessionSlidingTTL(t *testing.T) {
	ctx := context.Background()
	s, clk := newDBStore(t)
	token, _ := s.Create(ctx, domain.User{ID: "u"}, "", "", "", nil)
	// Look up just before expiry → refresh; then advance again within a fresh
	// window and confirm it still resolves.
	clk.advance(TTL - time.Hour)
	if _, ok, _ := s.Lookup(ctx, token); !ok {
		t.Fatal("session should still be valid before expiry")
	}
	clk.advance(TTL - time.Hour) // would have expired without the refresh
	if _, ok, _ := s.Lookup(ctx, token); !ok {
		t.Fatal("sliding TTL should keep the session alive")
	}
}

// However often it is used, a session ends MaxAge after it was created.
func TestDBSessionMaxAge(t *testing.T) {
	ctx := context.Background()
	s, clk := newDBStore(t)
	token, _ := s.Create(ctx, domain.User{ID: "u"}, "", "", "", nil)
	for clk.advance(TouchEvery + time.Minute); clk.t.Before(time.Unix(1_700_000_000, 0).Add(MaxAge)); clk.advance(TouchEvery + time.Minute) {
		if _, ok, _ := s.Lookup(ctx, token); !ok {
			t.Fatalf("session ended at %s, before MaxAge", clk.t)
		}
	}
	if _, ok, _ := s.Lookup(ctx, token); ok {
		t.Fatal("session still valid past MaxAge")
	}
}

func TestDBSessionCap(t *testing.T) {
	ctx := context.Background()
	s, clk := newDBStore(t)
	user := domain.User{ID: "u"}

	tokens := make([]string, 0, Cap+2)
	for range Cap + 2 {
		clk.advance(time.Second) // distinct created_at so eviction is deterministic
		tok, err := s.Create(ctx, user, "", "", "", nil)
		if err != nil {
			t.Fatal(err)
		}
		tokens = append(tokens, tok)
	}
	// The two oldest are evicted; the newest Cap survive.
	for i, tok := range tokens {
		_, ok, _ := s.Lookup(ctx, tok)
		wantAlive := i >= 2
		if ok != wantAlive {
			t.Fatalf("token %d alive=%v want %v", i, ok, wantAlive)
		}
	}
}

func TestDBSessionRevoke(t *testing.T) {
	ctx := context.Background()
	s, _ := newDBStore(t)
	user := domain.User{ID: "u"}
	t1, _ := s.Create(ctx, user, "", "", "", nil)
	t2, _ := s.Create(ctx, user, "", "", "", nil)

	if err := s.Revoke(ctx, t1); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := s.Lookup(ctx, t1); ok {
		t.Fatal("revoked session should be gone")
	}
	if _, ok, _ := s.Lookup(ctx, t2); !ok {
		t.Fatal("other session should survive")
	}

	if err := s.RevokeAllForUser(ctx, "u"); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := s.Lookup(ctx, t2); ok {
		t.Fatal("revoke-all should clear remaining sessions")
	}
}

func TestDBSessionRevokeOthers(t *testing.T) {
	ctx := context.Background()
	s, _ := newDBStore(t)
	kept, _ := s.Create(ctx, domain.User{ID: "u"}, "", "", "", nil)
	other, _ := s.Create(ctx, domain.User{ID: "u"}, "", "", "", nil)
	stranger, _ := s.Create(ctx, domain.User{ID: "user1"}, "", "", "", nil)
	sess, _, _ := s.Lookup(ctx, kept)

	if err := s.RevokeOthers(ctx, sess.ID); err != nil {
		t.Fatal(err)
	}
	for tok, want := range map[string]bool{kept: true, other: false, stranger: true} {
		if _, ok, _ := s.Lookup(ctx, tok); ok != want {
			t.Errorf("session alive = %v, want %v", ok, want)
		}
	}
}

func TestDBSessionPermissionRefresh(t *testing.T) {
	ctx := context.Background()
	s, _ := newDBStore(t)

	tokA, _ := s.Create(ctx, domain.User{ID: "u"}, "orgA", "", "", []string{"old"})
	tokB, _ := s.Create(ctx, domain.User{ID: "u"}, "orgB", "", "", []string{"old"})

	// Per-org refresh touches only orgA's session.
	if err := s.q.RefreshSessionPermissionsForOrg(ctx, platformsqlc.RefreshSessionPermissionsForOrgParams{
		Permissions: new(`["new"]`), UserID: "u", ActiveOrgID: new("orgA"),
	}); err != nil {
		t.Fatal(err)
	}
	a, _, _ := s.Lookup(ctx, tokA)
	b, _, _ := s.Lookup(ctx, tokB)
	if len(a.Permissions) != 1 || a.Permissions[0] != "new" {
		t.Fatalf("orgA perms = %v want [new]", a.Permissions)
	}
	if len(b.Permissions) != 1 || b.Permissions[0] != "old" {
		t.Fatalf("orgB perms = %v want [old]", b.Permissions)
	}
}

func TestDBSessionUpdateActiveOrg(t *testing.T) {
	ctx := context.Background()
	s, _ := newDBStore(t)
	tok, _ := s.Create(ctx, domain.User{ID: "u"}, "orgA", "", "", []string{"a"})

	if err := s.UpdateActiveOrg(ctx, tok, "orgB", []string{"b"}); err != nil {
		t.Fatal(err)
	}
	sess, ok, _ := s.Lookup(ctx, tok)
	if !ok || sess.ActiveOrgID != "orgB" || sess.Permissions[0] != "b" {
		t.Fatalf("after update = %+v", sess)
	}
}

func TestDBSessionOIDC(t *testing.T) {
	ctx := context.Background()
	s, clk := newDBStore(t)
	token, err := s.Create(ctx, domain.User{ID: "user1"}, "", "", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if sess, _, _ := s.Lookup(ctx, token); !sess.RevalidateAt.IsZero() {
		t.Fatalf("password session has a revalidation time %v", sess.RevalidateAt)
	}
	if _, _, ok, err := s.OIDC(ctx, token); ok || err != nil {
		t.Fatalf("OIDC on a password session = %v, %v", ok, err)
	}

	at := clk.now().Add(time.Hour).Truncate(time.Millisecond)
	rt := "v1:sealed"
	if err := s.SetOIDC(ctx, token, &rt, at); err != nil {
		t.Fatal(err)
	}
	sess, ok, err := s.Lookup(ctx, token)
	if err != nil || !ok || !sess.RevalidateAt.Equal(at) {
		t.Fatalf("lookup = %+v %v %v, want RevalidateAt %v", sess, ok, err, at)
	}
	gotRT, gotAt, ok, err := s.OIDC(ctx, token)
	if err != nil || !ok || gotRT == nil || *gotRT != rt || !gotAt.Equal(at) {
		t.Fatalf("OIDC = %v %v %v %v", gotRT, gotAt, ok, err)
	}
	if err := s.SetOIDC(ctx, token, nil, at); err != nil {
		t.Fatal(err)
	}
	if gotRT, _, ok, _ := s.OIDC(ctx, token); !ok || gotRT != nil {
		t.Fatalf("cleared refresh token = %v (ok %v)", gotRT, ok)
	}
}

// A session whose active org was deleted has no active org, and no
// permissions, from the next lookup on.
func TestDBSessionDropsDeletedActiveOrg(t *testing.T) {
	ctx := context.Background()
	db := dbtest.Platform(t)
	if _, err := db.ExecContext(ctx, `INSERT INTO users (id, name, email) VALUES ('u', 'u', 'u');
		INSERT INTO organizations (id, name, status) VALUES ('acme', 'Acme', 'deleting')`); err != nil {
		t.Fatal(err)
	}
	s := NewDBStore(platformsqlc.New(db), time.Now)
	tok, err := s.Create(ctx, domain.User{ID: "u"}, "acme", "", "", []string{"*"})
	if err != nil {
		t.Fatal(err)
	}
	sess, ok, err := s.Lookup(ctx, tok)
	if err != nil || !ok || sess.ActiveOrgID != "" || len(sess.Permissions) != 0 {
		t.Fatalf("lookup = %+v, %v, %v; want the session without its deleted org", sess, ok, err)
	}
}

// A member removed from their active org loses it, not just its permissions:
// middleware.ForOrg admits a session for its active org without a
// membership read.
func TestDBSessionClearActiveOrg(t *testing.T) {
	ctx := context.Background()
	db := dbtest.Platform(t)
	if _, err := db.ExecContext(ctx, `INSERT INTO users (id, name, email) VALUES ('u', 'u', 'u')`); err != nil {
		t.Fatal(err)
	}
	q := platformsqlc.New(db)
	s := NewDBStore(q, time.Now)
	gone, err := s.Create(ctx, domain.User{ID: "u"}, "acme", "", "", []string{"*"})
	if err != nil {
		t.Fatal(err)
	}
	other, err := s.Create(ctx, domain.User{ID: "u"}, "beta", "", "", []string{"*"})
	if err != nil {
		t.Fatal(err)
	}
	org := "acme"
	if err := q.ClearSessionActiveOrg(ctx, platformsqlc.ClearSessionActiveOrgParams{UserID: "u", ActiveOrgID: &org}); err != nil {
		t.Fatal(err)
	}
	if sess, ok, err := s.Lookup(ctx, gone); err != nil || !ok || sess.ActiveOrgID != "" || len(sess.Permissions) != 0 {
		t.Fatalf("lookup = %+v, %v, %v; want no active org", sess, ok, err)
	}
	if sess, _, _ := s.Lookup(ctx, other); sess.ActiveOrgID != "beta" || len(sess.Permissions) != 1 {
		t.Fatalf("another org's session changed: %+v", sess)
	}
}
