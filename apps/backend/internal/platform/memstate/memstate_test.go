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

	conn := domain.RunnerConnection{ID: "c1", OrgID: "o", RunnerID: "r", ConnectedAt: clk.now()}
	if err := reg.Register(ctx, conn); err != nil {
		t.Fatal(err)
	}
	list, _ := reg.ListForOrg(ctx, "o", "r")
	if len(list) != 1 || list[0].ID != "c1" {
		t.Fatalf("list = %v", list)
	}
	if _, ok, _ := reg.Get(ctx, "o", "r", "c1"); !ok {
		t.Fatal("get should find the connection")
	}

	// Stats round-trip, kept per connection: a second daemon of the runner
	// gets its own snapshot (newest first), one for no live connection is
	// dropped.
	fp := "fp-2"
	clk.advance(time.Second)
	if err := reg.Register(ctx, domain.RunnerConnection{ID: "c2", OrgID: "o", RunnerID: "r", Fingerprint: &fp, ConnectedAt: clk.now()}); err != nil {
		t.Fatal(err)
	}
	_ = reg.SetSystemStats(ctx, "o", "r", domain.SystemStats{ConnectionID: "c1", CPUCores: 8, Host: "web-1"})
	_ = reg.SetSystemStats(ctx, "o", "r", domain.SystemStats{ConnectionID: "c2", CPUCores: 4, Host: "web-2"})
	_ = reg.SetSystemStats(ctx, "o", "r", domain.SystemStats{ConnectionID: "gone", CPUCores: 2})
	stats, _ := reg.ListSystemStats(ctx, "o", "r")
	if len(stats) != 2 || stats[0].ConnectionID != "c2" || stats[0].Fingerprint != "fp-2" || stats[0].CPUCores != 4 ||
		stats[1].ConnectionID != "c1" || stats[1].Host != "web-1" {
		t.Fatalf("sysstats = %+v", stats)
	}
	if err := reg.Unregister(ctx, "o", "r", "c2", ""); err != nil {
		t.Fatal(err)
	}

	// TTL expiry without heartbeat drops the live record.
	clk.advance(2 * time.Minute)
	if got, _ := reg.ListForOrg(ctx, "o", "r"); len(got) != 0 {
		t.Fatalf("expected expiry, got %v", got)
	}

	// Heartbeat keeps a record alive across the TTL.
	clk2 := newClock()
	reg2 := NewConnectionRegistry(ConnRegistryDeps{TTL: time.Minute, Now: clk2.now})
	_ = reg2.Register(ctx, conn)
	clk2.advance(40 * time.Second)
	_ = reg2.Heartbeat(ctx, domain.RunnerConnection{OrgID: "o", RunnerID: "r", ID: "c1"})
	clk2.advance(40 * time.Second) // 80s total, but <60s since heartbeat
	if got, _ := reg2.ListForOrg(ctx, "o", "r"); len(got) != 1 {
		t.Fatalf("heartbeat should keep record alive, got %v", got)
	}

	// Unregister publishes a disconnected event and removes the record.
	_ = reg.Unregister(ctx, "o", "r", "c1", "token-revoked")
	if !pub.has("events.runner.") {
		t.Fatal("expected runner events published")
	}
	ev, ok := pub.payloads[len(pub.payloads)-1].(msg.RunnerDisconnectedEvent)
	if !ok || ev.Reason != "token-revoked" {
		t.Fatalf("disconnected event = %#v, want reason token-revoked", pub.payloads[len(pub.payloads)-1])
	}
}

// capturePublisher records published topics for assertions.
type capturePublisher struct {
	topics   []string
	payloads []any
}

func (p *capturePublisher) Publish(_ context.Context, topic string, payload any) error {
	p.topics = append(p.topics, topic)
	p.payloads = append(p.payloads, payload)
	return nil
}

func (p *capturePublisher) has(prefix string) bool {
	for _, s := range p.topics {
		if len(s) >= len(prefix) && s[:len(prefix)] == prefix {
			return true
		}
	}
	return false
}

// TestLiveMachinesCountsClonesSharingAFingerprint: cloned machines carry the
// fingerprint baked into their image, and each must count. Entries are scoped
// to the org and runner.
func TestLiveMachinesCountsClonesSharingAFingerprint(t *testing.T) {
	ctx := context.Background()
	clk := newClock()
	reg := NewConnectionRegistry(ConnRegistryDeps{Publisher: &capturePublisher{}, TTL: time.Minute, Now: clk.now})
	fp := "baked"
	for _, c := range []domain.RunnerConnection{
		{ID: "c1", OrgID: "o", RunnerID: "r", Fingerprint: &fp},
		{ID: "c2", OrgID: "o", RunnerID: "r", Fingerprint: &fp},
		{ID: "c3", OrgID: "o", RunnerID: "r2", Fingerprint: &fp},
		{ID: "c4", OrgID: "o", RunnerID: "r"},
	} {
		c.ConnectedAt = clk.now()
		if err := reg.Register(ctx, c); err != nil {
			t.Fatal(err)
		}
	}
	got := reg.LiveMachines()
	slices.Sort(got)
	if !slices.Equal(got, []string{"o|r2|baked", "o|r|baked", "o|r|baked", "o|r|c4"}) {
		t.Fatalf("LiveMachines = %v", got)
	}
}
