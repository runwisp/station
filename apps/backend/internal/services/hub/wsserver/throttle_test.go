package wsserver

import (
	"context"
	"log/slog"
	"testing"
	"time"

	"github.com/runwisp/station-backend/internal/platform/timex"
)

// A connection past its frames for the second is held until the next one,
// not dropped.
func TestThrottleHoldsAFloodingConnection(t *testing.T) {
	clk := timex.NewFake()
	s := &Server{clock: clk}
	conn := &WSConn{}
	for range maxFramesPerSecond {
		s.throttle(context.Background(), conn)
	}
	done := make(chan struct{})
	go func() {
		s.throttle(context.Background(), conn)
		close(done)
	}()
	select {
	case <-done:
		t.Fatal("frame past the limit went through within the same second")
	case <-time.After(50 * time.Millisecond):
	}
	clk.Advance(time.Second)
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("throttle still holding after the second passed")
	}
}

// A connection with maxUnapplied updates waiting to apply has its read loop
// held until one applies.
func TestAwaitAppliedHoldsReadLoop(t *testing.T) {
	srv := New(Config{Registry: newRecordingRegistry().ConnectionRegistry, Logger: slog.New(slog.DiscardHandler), Clock: timex.System()})
	conn := &WSConn{ID: "c1"}
	for seq := int64(1); seq <= maxUnapplied; seq++ {
		conn.acks.received(seq, false)
	}
	released := make(chan struct{})
	go func() {
		srv.awaitApplied(context.Background(), conn)
		close(released)
	}()
	select {
	case <-released:
		t.Fatal("read loop not held at the cap")
	case <-time.After(100 * time.Millisecond):
	}
	conn.acks.done(1)
	select {
	case <-released:
	case <-time.After(time.Second):
		t.Fatal("read loop still held after an update applied")
	}
}

// A held read loop leaves the daemon's pings unread, so it pongs unprompted
// every heartbeat interval, or the daemon drops the connection.
func TestAwaitAppliedPongsWhileHolding(t *testing.T) {
	clk := timex.NewFake()
	srv := New(Config{Registry: newRecordingRegistry().ConnectionRegistry, Logger: slog.New(slog.DiscardHandler), Clock: clk})
	conn := &WSConn{ID: "c1", send: make(chan []byte, 8)}
	for seq := int64(1); seq <= maxUnapplied; seq++ {
		conn.acks.received(seq, false)
	}
	go srv.awaitApplied(t.Context(), conn)
	start := clk.Now()
	for len(conn.send) < 2 {
		if clk.Now().Sub(start) > 3*DefaultHeartbeatInterval {
			t.Fatalf("pongs after three heartbeat intervals = %d, want 2", len(conn.send))
		}
		clk.Advance(50 * time.Millisecond)
		time.Sleep(time.Millisecond)
	}
	if got := string(<-conn.send); got != string(pongFrame) {
		t.Fatalf("frame = %s, want a pong", got)
	}
	conn.acks.done(1)
}

// A read loop held while nothing applies (a done report was lost, so the
// oldest update waits for good) is given up on after maxApplyStall, so the
// connection can be closed and resent instead of wedging forever. Progress
// restarts the stall clock.
func TestAwaitAppliedGivesUpWhenNothingApplies(t *testing.T) {
	clk := timex.NewFake()
	srv := New(Config{Registry: newRecordingRegistry().ConnectionRegistry, Logger: slog.New(slog.DiscardHandler), Clock: clk})
	conn := &WSConn{ID: "c1"}
	for seq := int64(1); seq <= maxUnapplied+1; seq++ {
		conn.acks.received(seq, false)
	}
	result := make(chan bool, 1)
	go func() { result <- srv.awaitApplied(context.Background(), conn) }()
	advance := func(d time.Duration) {
		for end := clk.Now().Add(d); clk.Now().Before(end); {
			clk.Advance(50 * time.Millisecond)
			time.Sleep(time.Millisecond)
		}
	}
	advance(maxApplyStall - time.Minute)
	conn.acks.done(1) // progress: one fewer waiting
	advance(maxApplyStall - time.Minute)
	select {
	case ok := <-result:
		t.Fatalf("gave up (%v) although an update applied within the stall window", ok)
	default:
	}
	advance(2 * time.Minute)
	select {
	case ok := <-result:
		if ok {
			t.Fatal("awaitApplied = true, want false after the stall")
		}
	case <-time.After(time.Second):
		t.Fatal("still holding after maxApplyStall with nothing applied")
	}
}

// An org with maxUnappliedPerOrg updates queued, across connections closed
// since too, holds a fresh connection's read loop until one applies; another
// org's isn't held.
func TestAwaitAppliedHoldsOrgAtItsCap(t *testing.T) {
	srv := New(Config{Registry: newRecordingRegistry().ConnectionRegistry, Logger: slog.New(slog.DiscardHandler), Clock: timex.System()})
	srv.addUnapplied("org-a", maxUnappliedPerOrg)
	other := &WSConn{ID: "c2", OrgID: "org-b"}
	srv.awaitApplied(context.Background(), other) // returns at once
	released := make(chan struct{})
	go func() {
		srv.awaitApplied(context.Background(), &WSConn{ID: "c1", OrgID: "org-a"})
		close(released)
	}()
	select {
	case <-released:
		t.Fatal("read loop not held at the org's cap")
	case <-time.After(100 * time.Millisecond):
	}
	srv.ReportDone("org-a", "closed-conn", 7, false)
	select {
	case <-released:
	case <-time.After(time.Second):
		t.Fatal("read loop still held after one of the org's updates applied")
	}
}

// Done reports lost on the way leave an org's count stuck; once the org's
// last connection goes it starts over, so a reconnect isn't held for good.
// Another org's count is kept.
func TestUnappliedResetWithTheOrgsLastConnection(t *testing.T) {
	srv := New(Config{Registry: newRecordingRegistry().ConnectionRegistry, Logger: slog.New(slog.DiscardHandler), Clock: timex.System()})
	a1, a2 := &WSConn{ID: "a1", OrgID: "org-a", RunnerID: "r"}, &WSConn{ID: "a2", OrgID: "org-a", RunnerID: "r"}
	b := &WSConn{ID: "b1", OrgID: "org-b", RunnerID: "r"}
	for _, c := range []*WSConn{a1, a2, b} {
		if !srv.add(c) {
			t.Fatal("add refused")
		}
	}
	srv.addUnapplied("org-a", maxUnappliedPerOrg)
	srv.addUnapplied("org-b", 3)
	srv.remove(a1)
	if n := srv.orgUnapplied("org-a"); n != maxUnappliedPerOrg {
		t.Fatalf("reset with a connection left: %d", n)
	}
	srv.remove(a2)
	if n := srv.orgUnapplied("org-a"); n != 0 {
		t.Fatalf("after the last connection: %d, want 0", n)
	}
	if n := srv.orgUnapplied("org-b"); n != 3 {
		t.Fatalf("other org: %d, want 3", n)
	}
}
