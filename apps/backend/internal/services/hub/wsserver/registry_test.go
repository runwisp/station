package wsserver

import (
	"context"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/runwisp/station-backend/internal/platform/timex"
)

// A socket that authenticated before its token was revoked, or its org
// deleted, and sends its hello after is refused, not added; other tokens
// and orgs still connect, and the refusal lapses after revokedFor.
func TestServer_RevokeRefusesHandshakeInFlight(t *testing.T) {
	clk := timex.NewFake()
	s := New(Config{Clock: clk})
	conn := func(id, org, hash string) *WSConn {
		return &WSConn{ID: id, OrgID: org, RunnerID: "r", tokenHash: hash, send: make(chan []byte, 1)}
	}
	s.CloseRunner("o", "r", "revoked-hash", "token-revoked")
	s.CloseOrg("gone")
	if s.add(conn("c-1", "o", "revoked-hash")) {
		t.Fatal("socket of a revoked token added")
	}
	if !s.isRevoked(conn("c-1", "o", "revoked-hash")) {
		t.Fatal("refusal not reported as a revoke")
	}
	if s.add(conn("c-2", "gone", "other-hash")) {
		t.Fatal("socket of a deleted org added")
	}
	if !s.add(conn("c-3", "o", "live-hash")) {
		t.Fatal("socket of another token refused")
	}
	// A deleted runner's id may be reused at once: only its tokens are refused.
	s.CloseRunner("o", "r2", "", "runner-deleted")
	c4 := conn("c-4", "o", "new-hash")
	c4.RunnerID = "r2"
	if !s.add(c4) {
		t.Fatal("re-created runner's socket refused")
	}
	clk.Advance(s.revokedFor() + time.Second)
	if !s.add(conn("c-5", "o", "revoked-hash")) {
		t.Fatal("refusal outlived revokedFor")
	}
}

// A socket whose token was dropped while its disconnect got lost closes at
// its next ping, unanswered.
func TestServer_PingClosesDroppedToken(t *testing.T) {
	s := New(Config{Dropped: func(h string) bool { return h == "dropped-hash" }})
	conn := &WSConn{ID: "c-1", OrgID: "o", RunnerID: "r", tokenHash: "dropped-hash", send: make(chan []byte, 1)}
	s.handlePing(context.Background(), conn)
	if !s.isRevoked(conn) {
		t.Fatal("dropped token not revoked at ping")
	}
	if len(conn.send) != 0 {
		t.Fatal("ping of a dropped token answered")
	}
}

// Two daemons of one runner keep a connection each: both stay routable,
// newest first, and dropping one keeps the other.
func TestServer_RunnerKeepsEveryConnection(t *testing.T) {
	s := New(Config{})
	at := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	fa, fb := "inst-a", "inst-b"
	older := &WSConn{ID: "c-a", OrgID: "o", RunnerID: "r", Fingerprint: &fa, ConnectedAt: at, send: make(chan []byte, 1)}
	newer := &WSConn{ID: "c-b", OrgID: "o", RunnerID: "r", Fingerprint: &fb, ConnectedAt: at.Add(time.Second), send: make(chan []byte, 1)}
	s.add(newer)
	s.add(older)

	if got := s.RunnerConns("o", "r"); !slices.Equal(got, []string{"c-b", "c-a"}) {
		t.Fatalf("RunnerConns = %v, want [c-b c-a]", got)
	}
	for _, c := range []*WSConn{older, newer} {
		if err := s.Send(c.ID, "ping", nil); err != nil {
			t.Errorf("send to %s: %v", c.ID, err)
		}
	}
	s.remove(newer)
	if got := s.RunnerConns("o", "r"); !slices.Equal(got, []string{"c-a"}) {
		t.Errorf("after removing c-b: %v", got)
	}
	s.remove(older)
	if got := s.RunnerConns("o", "r"); len(got) != 0 {
		t.Errorf("runner with no connection left: %v", got)
	}
}

// A runner past maxConnsPerRunner gets no more connections; other runners
// are unaffected.
func TestServer_RunnerConnectionsCapped(t *testing.T) {
	s := New(Config{})
	conn := func(id, runner, inst string) *WSConn {
		return &WSConn{ID: id, OrgID: "o", RunnerID: runner, Fingerprint: &inst, send: make(chan []byte, 1)}
	}
	for i := range maxConnsPerRunner {
		if !s.add(conn(fmt.Sprint("c-", i), "r", fmt.Sprint("i-", i))) {
			t.Fatalf("connection %d refused", i)
		}
	}
	if s.add(conn("extra", "r", "new")) {
		t.Fatal("connection past the cap admitted")
	}
	if !s.add(conn("other", "r2", "i-0")) {
		t.Fatal("another runner refused")
	}
}

// An org past maxConnsPerOrg gets no more connections, whichever runner they
// are for; other orgs are unaffected.
func TestServer_OrgConnectionsCapped(t *testing.T) {
	s := New(Config{})
	conn := func(id, org, runner, inst string) *WSConn {
		return &WSConn{ID: id, OrgID: org, RunnerID: runner, Fingerprint: &inst, send: make(chan []byte, 1)}
	}
	for i := range maxConnsPerOrg {
		if !s.add(conn(fmt.Sprint("c-", i), "o", fmt.Sprint("r-", i%100), fmt.Sprint("i-", i))) {
			t.Fatalf("connection %d refused", i)
		}
	}
	if s.add(conn("extra", "o", "r-new", "new")) {
		t.Fatal("connection past the org cap admitted")
	}
	if !s.add(conn("other", "o2", "r-0", "i-0")) {
		t.Fatal("another org refused")
	}
}
