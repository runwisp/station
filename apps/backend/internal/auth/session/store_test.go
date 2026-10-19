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

