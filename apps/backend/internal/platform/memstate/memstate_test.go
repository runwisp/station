package memstate

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/runwisp/station-backend/internal/msg"

	"github.com/runwisp/station-backend/internal/domain"
)

// testClock is a manually-advanced clock for deterministic TTL tests.
type testClock struct{ t time.Time }

func (c *testClock) now() time.Time { return c.t }

func (c *testClock) advance(d time.Duration) { c.t = c.t.Add(d) }

func newClock() *testClock { return &testClock{t: time.Unix(1_700_000_000, 0).UTC()} }

func TestWakeBumpClaimPark(t *testing.T) {
	ctx := context.Background()
	w := NewWakeIndex()

	// Bump inserts; a later Bump never raises the score.
	if err := w.Bump(ctx, "org1", 100); err != nil {
		t.Fatal(err)
	}
	if err := w.Bump(ctx, "org1", 500); err != nil {
		t.Fatal(err)
	}
	// org2 due later than org1.
	_ = w.Bump(ctx, "org2", 200)

	ids, lease, err := w.Claim(ctx, 1000, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(ids) != 2 || ids[0] != "org1" || ids[1] != "org2" {
		t.Fatalf("claim order = %v want [org1 org2]", ids)
	}

	// A second claim before park finds nothing (both leased into the future).
	if got, _, _ := w.Claim(ctx, 1000, 10); len(got) != 0 {
		t.Fatalf("expected leased orgs invisible, got %v", got)
	}

	// Park CAS: org1 parks to its next wake; a concurrent Bump on org2 below the
	// lease must survive Park.
	_ = w.Bump(ctx, "org2", 1500) // below lease → resurfaces
	if err := w.Park(ctx, "org1", lease, 9000); err != nil {
		t.Fatal(err)
	}
	if err := w.Park(ctx, "org2", lease, 9000); err != nil {
		t.Fatal(err)
	}

	due, _, _ := w.Claim(ctx, 2000, 10)
	if len(due) != 1 || due[0] != "org2" {
		t.Fatalf("expected only org2 resurfaced by Bump, got %v", due)
	}
}

func TestWakeBumpLowers(t *testing.T) {
	ctx := context.Background()
	w := NewWakeIndex()
	_ = w.Schedule(ctx, "org1", 500)
	_ = w.Bump(ctx, "org1", 100) // lower → applies
	ids, _, _ := w.Claim(ctx, 200, 10)
	if len(ids) != 1 {
		t.Fatalf("expected org1 due after lowering bump, got %v", ids)
	}
}

// A removed org is never claimed again, and parking its old lease does not
// bring it back.
func TestWakeRemove(t *testing.T) {
	ctx := context.Background()
	w := NewWakeIndex()
	_ = w.Schedule(ctx, "org1", 100)
	_ = w.Schedule(ctx, "org2", 100)
	ids, lease, _ := w.Claim(ctx, 200, 10)
	if len(ids) != 2 {
		t.Fatalf("expected both orgs due, got %v", ids)
	}
	_ = w.Remove(ctx, "org1")
	_ = w.Park(ctx, "org1", lease, 300)
	_ = w.Park(ctx, "org2", lease, 300)
	if ids, _, _ := w.Claim(ctx, 400, 10); len(ids) != 1 || ids[0] != "org2" {
		t.Fatalf("expected only org2 after removing org1, got %v", ids)
	}
}

func TestIdempotencyBeginReplayInflight(t *testing.T) {
	ctx := context.Background()
	clk := newClock()
	s := NewIdempotencyStore(clk.now)

	_, st, _ := s.Begin(ctx, "u", "k")
	if st != BeginProceed {
		t.Fatalf("first begin = %v want proceed", st)
	}
	if _, st, _ := s.Begin(ctx, "u", "k"); st != BeginInFlight {
		t.Fatalf("concurrent begin = %v want inflight", st)
	}

	_ = s.Finish(ctx, "u", "k", IdempotencyResponse{StatusCode: 201}, true)
	resp, st, _ := s.Begin(ctx, "u", "k")
	if st != BeginReplay || resp.StatusCode != 201 {
		t.Fatalf("begin after finish = %v %d want replay 201", st, resp.StatusCode)
	}

	// Release path: a non-cached finish lets a retry re-proceed.
	_, _, _ = s.Begin(ctx, "u", "k2")
	_ = s.Finish(ctx, "u", "k2", IdempotencyResponse{}, false)
	if _, st, _ := s.Begin(ctx, "u", "k2"); st != BeginProceed {
		t.Fatalf("begin after release = %v want proceed", st)
	}

	// Inflight reservation expires after its TTL.
	_, _, _ = s.Begin(ctx, "u", "k3")
	clk.advance(idemInflightTTL + time.Second)
	if _, st, _ := s.Begin(ctx, "u", "k3"); st != BeginProceed {
		t.Fatalf("begin after inflight TTL = %v want proceed", st)
	}
}

func TestConnectionRegistryRoundTrip(t *testing.T) {
	ctx := context.Background()
	clk := newClock()
	pub := &capturePublisher{}
	reg := NewConnectionRegistry(ConnRegistryDeps{Publisher: pub, TTL: time.Minute, Now: clk.now})

