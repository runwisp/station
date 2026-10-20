package wsserver

import (
	"fmt"
	"slices"
	"testing"
	"time"
)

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
