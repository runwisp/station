package memstate

import (
	"context"
	"math/rand/v2"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/runwisp/station-backend/internal/msg"

	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/testutil/pubrec"
)

// testClock is a manually-advanced clock for deterministic TTL tests.
type testClock struct{ t time.Time }

func (c *testClock) now() time.Time { return c.t }

func (c *testClock) advance(d time.Duration) { c.t = c.t.Add(d) }

func newClock() *testClock { return &testClock{t: time.Unix(1_700_000_000, 0).UTC()} }

func TestWakeBumpClaimPark(t *testing.T) {
	w := NewWakeIndex()

	// Bump inserts; a later Bump never raises the score.
	w.Bump("org1", 100)
	w.Bump("org1", 500)
	// org2 due later than org1.
	w.Bump("org2", 200)

	ids, lease := w.Claim(1000, 10)
	if len(ids) != 2 || ids[0] != "org1" || ids[1] != "org2" {
		t.Fatalf("claim order = %v want [org1 org2]", ids)
	}

	// A second claim before park finds nothing (both leased into the future).
	if got, _ := w.Claim(1000, 10); len(got) != 0 {
		t.Fatalf("expected leased orgs invisible, got %v", got)
	}

	// Park CAS: org1 parks to its next wake; a concurrent Bump on org2 below the
	// lease must survive Park.
	w.Bump("org2", 1500) // below lease → resurfaces
	w.Park("org1", lease, 9000)
	w.Park("org2", lease, 9000)

	due, _ := w.Claim(2000, 10)
	if len(due) != 1 || due[0] != "org2" {
		t.Fatalf("expected only org2 resurfaced by Bump, got %v", due)
	}
}

func TestWakeBumpLowers(t *testing.T) {
	w := NewWakeIndex()
	w.Schedule("org1", 500)
	w.Bump("org1", 100) // lower → applies
	ids, _ := w.Claim(200, 10)
	if len(ids) != 1 {
		t.Fatalf("expected org1 due after lowering bump, got %v", ids)
	}
}

// A removed org is never claimed again, and parking its old lease does not
// bring it back.
func TestWakeRemove(t *testing.T) {
	w := NewWakeIndex()
	w.Schedule("org1", 100)
	w.Schedule("org2", 100)
	ids, lease := w.Claim(200, 10)
	if len(ids) != 2 {
		t.Fatalf("expected both orgs due, got %v", ids)
	}
	w.Remove("org1")
	w.Park("org1", lease, 300)
	w.Park("org2", lease, 300)
	if ids, _ := w.Claim(400, 10); len(ids) != 1 || ids[0] != "org2" {
		t.Fatalf("expected only org2 after removing org1, got %v", ids)
	}
}

// The earliest org comes first whatever order wakes are set, claimed, parked
// and removed in, checked against a plain map.
func TestWakeOrder(t *testing.T) {
	rng := rand.New(rand.NewPCG(1, 2)) //nolint:gosec // a repeatable test sequence
	w, want := NewWakeIndex(), map[string]int64{}
	earliest := func() (id string) {
		for o, at := range want {
			if id == "" || at < want[id] || at == want[id] && o < id {
				id = o
			}
		}
		return id
	}
	for i := range 5000 {
		org, at := strconv.Itoa(rng.IntN(50)), rng.Int64N(1000)
		cur, known := want[org]
		switch rng.IntN(6) {
		case 0:
			w.Schedule(org, at)
			want[org] = at
		case 1:
			w.Bump(org, at)
			if !known || at < cur {
				want[org] = at
			}
		case 2:
			w.EnsureMembers([]string{org}, at)
			if !known {
				want[org] = at
			}
		case 3:
			w.Remove(org)
			delete(want, org)
		case 4:
			w.Park(org, cur, at)
			if known {
				want[org] = at
			}
		case 5:
			ids, lease := w.Claim(at, 3)
			for _, id := range ids {
				if first := earliest(); id != first || want[id] > at {
					t.Fatalf("step %d: claimed %s (due %d) at %d, want %s", i, id, want[id], at, first)
				}
				want[id] = lease
			}
			if first := earliest(); len(ids) < 3 && first != "" && want[first] <= at {
				t.Fatalf("step %d: %s is due and was not claimed", i, first)
			}
		}
		next, ok := w.Next()
		if first := earliest(); ok != (first != "") || ok && next != want[first] {
			t.Fatalf("step %d: next = %d %v, want %d", i, next, ok, want[first])
		}
	}
}

func TestIdempotencyBeginReplayInflight(t *testing.T) {
	clk := newClock()
	s := NewIdempotencyStore(clk.now)

	_, st := s.Begin("u", "k")
	if st != BeginProceed {
		t.Fatalf("first begin = %v want proceed", st)
	}
	if _, st := s.Begin("u", "k"); st != BeginInFlight {
		t.Fatalf("concurrent begin = %v want inflight", st)
	}

	s.Finish("u", "k", IdempotencyResponse{StatusCode: 201}, true)
	resp, st := s.Begin("u", "k")
	if st != BeginReplay || resp.StatusCode != 201 {
		t.Fatalf("begin after finish = %v %d want replay 201", st, resp.StatusCode)
	}

	// Release path: a non-cached finish lets a retry re-proceed.
	s.Begin("u", "k2")
	s.Finish("u", "k2", IdempotencyResponse{}, false)
	if _, st := s.Begin("u", "k2"); st != BeginProceed {
		t.Fatalf("begin after release = %v want proceed", st)
	}

	// Inflight reservation expires after its TTL.
	s.Begin("u", "k3")
	clk.advance(idemInflightTTL + time.Second)
	if _, st := s.Begin("u", "k3"); st != BeginProceed {
		t.Fatalf("begin after inflight TTL = %v want proceed", st)
	}
}

func TestConnectionRegistryRoundTrip(t *testing.T) {
	ctx := context.Background()
	clk := newClock()
	pub := &pubrec.Publisher{}
	reg := NewConnectionRegistry(ConnRegistryDeps{Publisher: pub, TTL: time.Minute, Now: clk.now})

	conn := domain.RunnerConnection{ID: "c1", OrgID: "o", RunnerID: "r", ConnectedAt: clk.now()}
	if err := reg.Register(ctx, conn); err != nil {
		t.Fatal(err)
	}
	list := reg.ListForOrg("o", "r")
	if len(list) != 1 || list[0].ID != "c1" {
		t.Fatalf("list = %v", list)
	}
	if _, ok := reg.Get("o", "r", "c1"); !ok {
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
	reg.SetSystemStats("o", "r", domain.SystemStats{ConnectionID: "c1", CPUCores: 8, Host: "web-1"})
	reg.SetSystemStats("o", "r", domain.SystemStats{ConnectionID: "c2", CPUCores: 4, Host: "web-2"})
	reg.SetSystemStats("o", "r", domain.SystemStats{ConnectionID: "gone", CPUCores: 2})
	stats := reg.ListSystemStats("o", "r")
	if len(stats) != 2 || stats[0].ConnectionID != "c2" || stats[0].Fingerprint != "fp-2" || stats[0].CPUCores != 4 ||
		stats[1].ConnectionID != "c1" || stats[1].Host != "web-1" {
		t.Fatalf("sysstats = %+v", stats)
	}
	reg.Unregister(ctx, "o", "r", "c2", "")

	// TTL expiry without heartbeat drops the live record.
	clk.advance(2 * time.Minute)
	if got := reg.ListForOrg("o", "r"); len(got) != 0 {
		t.Fatalf("expected expiry, got %v", got)
	}

	// Heartbeat keeps a record alive across the TTL.
	clk2 := newClock()
	reg2 := NewConnectionRegistry(ConnRegistryDeps{TTL: time.Minute, Now: clk2.now})
	_ = reg2.Register(ctx, conn)
	clk2.advance(40 * time.Second)
	reg2.Heartbeat(domain.RunnerConnection{OrgID: "o", RunnerID: "r", ID: "c1"})
	clk2.advance(40 * time.Second) // 80s total, but <60s since heartbeat
	if got := reg2.ListForOrg("o", "r"); len(got) != 1 {
		t.Fatalf("heartbeat should keep record alive, got %v", got)
	}

	// Unregister publishes a disconnected event and removes the record.
	reg.Unregister(ctx, "o", "r", "c1", "token-revoked")
	if !slices.ContainsFunc(pub.Events(), func(e pubrec.Event) bool { return strings.HasPrefix(e.Topic, "events.runner.") }) {
		t.Fatal("expected runner events published")
	}
	last := pub.Events()[len(pub.Events())-1].Payload
	ev, ok := last.(msg.RunnerDisconnectedEvent)
	if !ok || ev.Reason != "token-revoked" {
		t.Fatalf("disconnected event = %#v, want reason token-revoked", last)
	}
}

// TestLiveMachinesCountsClonesSharingAFingerprint: cloned machines carry the
// fingerprint baked into their image, and each must count. Entries are scoped
// to the org and runner.
func TestLiveMachinesCountsClonesSharingAFingerprint(t *testing.T) {
	ctx := context.Background()
	clk := newClock()
	reg := NewConnectionRegistry(ConnRegistryDeps{Publisher: &pubrec.Publisher{}, TTL: time.Minute, Now: clk.now})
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
