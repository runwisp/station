package wsserver

import (
	"context"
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
	srv := New(Config{Registry: newRecordingRegistry().ConnectionRegistry, Logger: discardLogger(), Clock: timex.System()})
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

// A read loop held while nothing applies (a done report was lost, so the
// oldest update waits for good) is given up on after maxApplyStall, so the
// connection can be closed and resent instead of wedging forever. Progress
// restarts the stall clock.
func TestAwaitAppliedGivesUpWhenNothingApplies(t *testing.T) {
	clk := timex.NewFake()
	srv := New(Config{Registry: newRecordingRegistry().ConnectionRegistry, Logger: discardLogger(), Clock: clk})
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

