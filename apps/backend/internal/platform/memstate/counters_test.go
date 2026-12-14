package memstate

import (
	"context"
	"fmt"
	"testing"
	"time"
)

func TestConcurrencyClaimReleaseSync(t *testing.T) {
	ctx := context.Background()
	c := NewConcurrencyChecker(nil)

	// runnerLimit 2, taskLimit unlimited.
	ok, _ := c.TryClaim(ctx, "o", "r", "t", 2, 0)
	if !ok {
		t.Fatal("first claim should succeed")
	}
	ok, _ = c.TryClaim(ctx, "o", "r", "t2", 2, 0)
	if !ok {
		t.Fatal("second claim under runner limit should succeed")
	}
	if ok, _ := c.TryClaim(ctx, "o", "r", "t3", 2, 0); ok {
		t.Fatal("third claim should breach runner limit")
	}

	// Release one runner slot → a claim fits again.
	_ = c.Release(ctx, "o", "r", "t")
	if ok, _ := c.TryClaim(ctx, "o", "r", "t4", 2, 0); !ok {
		t.Fatal("claim after release should succeed")
	}

	// Task limit: two on the same task, third refused.
	_ = c.Sync(ctx, "o", map[string]int{"r": 0}, map[string]int{"task": 0}) // reset
	ok1, _ := c.TryClaim(ctx, "o", "ra", "task", 0, 1)
	if !ok1 {
		t.Fatal("first task claim should succeed")
	}
	if ok, _ := c.TryClaim(ctx, "o", "rb", "task", 0, 1); ok {
		t.Fatal("second task claim should breach task limit")
	}

	// Sync lowers a counter to the authoritative truth.
	_ = c.Sync(ctx, "o", nil, map[string]int{"task": 0})
	if ok, _ := c.TryClaim(ctx, "o", "rc", "task", 0, 1); !ok {
		t.Fatal("after sync-to-zero a task claim should fit")
	}
}

func TestConcurrencyCounterTTL(t *testing.T) {
	ctx := context.Background()
	clk := newClock()
	c := NewConcurrencyChecker(clk.now)
	_, _ = c.TryClaim(ctx, "o", "r", "t", 1, 0)
	// Past CounterTTL the orphaned counter is treated as absent.
	clk.advance(concCounterTTL + time.Second)
	if ok, _ := c.TryClaim(ctx, "o", "r", "t2", 1, 0); !ok {
		t.Fatal("expired counter should free the slot")
	}
}

// Sync keeps a counter backed by live rows alive past the original TTL, but
// never resurrects one that already expired (lower-only).
func TestConcurrencySyncRefreshesTTL(t *testing.T) {
	ctx := context.Background()
	clk := newClock()
	c := NewConcurrencyChecker(clk.now)
	_, _ = c.TryClaim(ctx, "o", "r", "t", 1, 0)
	clk.advance(concCounterTTL - time.Minute)
	_ = c.Sync(ctx, "o", map[string]int{"r": 1}, nil)
	clk.advance(concCounterTTL - time.Minute)
	if ok, _ := c.TryClaim(ctx, "o", "r", "t2", 1, 0); ok {
		t.Fatal("held slot expired despite sync")
	}

	clk.advance(concCounterTTL + time.Second)
	_ = c.Sync(ctx, "o", map[string]int{"r": 1}, nil)
	if ok, _ := c.TryClaim(ctx, "o", "r", "t2", 1, 0); !ok {
		t.Fatal("sync resurrected an expired counter")
	}
}

// A slot whose row vanished without a release (its task deleted mid-run) is
// freed by the first Sync past the grace, not the 2h TTL; a fresh claim the
// counts can't see yet survives, and so does another org's counter.
func TestConcurrencySyncDropsAbsentCounters(t *testing.T) {
	ctx := context.Background()
	clk := newClock()
	c := NewConcurrencyChecker(clk.now)
	_, _ = c.TryClaim(ctx, "o", "r", "gone", 1, 1)
	_, _ = c.TryClaim(ctx, "other", "r", "t", 1, 1)
	_ = c.Sync(ctx, "o", nil, nil)
	if ok, _ := c.TryClaim(ctx, "o", "r", "t2", 1, 0); ok {
		t.Fatal("a claim within the grace was dropped")
	}

	clk.advance(absentGrace)
	_ = c.Sync(ctx, "o", nil, nil)
	if ok, _ := c.TryClaim(ctx, "o", "r", "t2", 1, 0); !ok {
		t.Fatal("leaked runner slot still held after sync")
	}
	if ok, _ := c.TryClaim(ctx, "other", "r", "t", 1, 1); ok {
		t.Fatal("sync of one org dropped another org's counter")
	}
}

// Counters start empty at boot: the first Sync per org raises them to the DB
// truth so executions still running across a restart hold their slots; later
// Syncs are lower-only again.
func TestConcurrencyFirstSyncRaises(t *testing.T) {
	ctx := context.Background()
	c := NewConcurrencyChecker(nil)
	_ = c.Sync(ctx, "o", map[string]int{"r": 1}, map[string]int{"t": 1})
	if ok, _ := c.TryClaim(ctx, "o", "r2", "t", 0, 1); ok {
		t.Fatal("task limit ignored an execution running since before boot")
	}
	if ok, _ := c.TryClaim(ctx, "o", "r", "t2", 1, 0); ok {
		t.Fatal("runner limit ignored an execution running since before boot")
	}

	_ = c.Sync(ctx, "o", nil, map[string]int{"t": 0})
	_ = c.Sync(ctx, "o", nil, map[string]int{"t": 2})
	if ok, _ := c.TryClaim(ctx, "o", "r2", "t", 0, 1); !ok {
		t.Fatal("a later sync raised a counter")
	}
}

// A lookup that read the token row before a revoke can't put the revoked
// token back in the cache after Del.
func TestRunnerAuthCacheDelBlocksSet(t *testing.T) {
	ctx := context.Background()
	clk := newClock()
	c := NewRunnerAuthCache(clk.now)
	_ = c.Del(ctx, "hash")
	_ = c.Set(ctx, "hash", RunnerAuthEntry{OrgID: "o"}, time.Minute)
	if _, ok, _ := c.Get(ctx, "hash"); ok {
		t.Fatal("deleted token cached again")
	}
	if !c.Dropped("hash") || c.Dropped("other") {
		t.Fatal("Dropped doesn't report the deleted token alone")
	}
	clk.advance(delHold)
	if c.Dropped("hash") {
		t.Fatal("Dropped outlived delHold")
	}
	_ = c.Set(ctx, "hash", RunnerAuthEntry{OrgID: "o"}, time.Minute)
	if _, ok, _ := c.Get(ctx, "hash"); !ok {
		t.Fatal("token still uncacheable after delHold")
	}
}

func TestRunnerAuthCacheTTL(t *testing.T) {
	ctx := context.Background()
	clk := newClock()
	c := NewRunnerAuthCache(clk.now)
	ent := RunnerAuthEntry{OrgID: "o", RunnerID: "r"}
	_ = c.Set(ctx, "hash", ent, time.Minute)
	if got, ok, _ := c.Get(ctx, "hash"); !ok || got.OrgID != "o" {
		t.Fatalf("get after set = %+v %v", got, ok)
	}
	clk.advance(2 * time.Minute)
	if _, ok, _ := c.Get(ctx, "hash"); ok {
		t.Fatal("entry should have expired")
	}
	// Zero TTL is a no-op.
	_ = c.Set(ctx, "h2", ent, 0)
	if _, ok, _ := c.Get(ctx, "h2"); ok {
		t.Fatal("zero-ttl set should store nothing")
	}
}

func TestNotifyDedup(t *testing.T) {
	ctx := context.Background()
	clk := newClock()
	d := NewNotifyDedup(clk.now)

	if n, _ := d.Coalesce(ctx, "k", time.Minute); n != 1 {
		t.Fatalf("first coalesce = %d want 1", n)
	}
	if n, _ := d.Coalesce(ctx, "k", time.Minute); n != 2 {
		t.Fatalf("second coalesce = %d want 2", n)
	}
	clk.advance(2 * time.Minute) // window lapses → resets
	if n, _ := d.Coalesce(ctx, "k", time.Minute); n != 1 {
		t.Fatalf("coalesce after window = %d want 1", n)
	}

	if was, _ := d.WasSent(ctx, "s"); was {
		t.Fatal("sent marker should be absent")
	}
	_ = d.MarkSent(ctx, "s", time.Minute)
	if was, _ := d.WasSent(ctx, "s"); !was {
		t.Fatal("sent marker should be present")
	}
	clk.advance(2 * time.Minute)
	if was, _ := d.WasSent(ctx, "s"); was {
		t.Fatal("sent marker should have expired")
	}

	if ok, _ := d.ClaimSent(ctx, "c", time.Hour); !ok {
		t.Fatal("first claim should win")
	}
	if ok, _ := d.ClaimSent(ctx, "c", time.Hour); ok {
		t.Fatal("second claim of a live marker should lose")
	}
	if was, _ := d.ClearSent(ctx, "c"); !was {
		t.Fatal("clearing a live marker should report it existed")
	}
	if was, _ := d.WasSent(ctx, "c"); was {
		t.Fatal("cleared marker should be absent")
	}
	if was, err := d.ClearSent(ctx, "never-set"); err != nil || was {
		t.Fatalf("clearing an absent marker must be a no-op: was=%v err=%v", was, err)
	}
	_ = d.MarkSent(ctx, "e", time.Minute)
	clk.advance(2 * time.Minute)
	if ok, _ := d.ClaimSent(ctx, "e", time.Hour); !ok {
		t.Fatal("an expired marker should be claimable")
	}
}

func TestRateLimiterFixedWindow(t *testing.T) {
	ctx := context.Background()
	clk := newClock()
	r := NewRateLimiter(clk.now)
	allow := func() bool {
		ok, _, _ := r.Allow(ctx, "ip", "auth", 2, time.Minute)
		return ok
	}
	if !allow() {
		t.Fatal("first request should be allowed")
	}
	if !allow() {
		t.Fatal("second request should be allowed")
	}
	if allow() {
		t.Fatal("third request in window should be denied")
	}
	clk.advance(time.Minute + time.Second)
	if !allow() {
		t.Fatal("request in fresh window should be allowed")
	}
}

// TestIdempotencySweepsExpired: one-shot keys are never read again, so only
// the amortized sweep on Begin reclaims them.
func TestIdempotencySweepsExpired(t *testing.T) {
	ctx := context.Background()
	clk := newClock()
	s := NewIdempotencyStore(clk.now)
	for i := range 50 {
		k := fmt.Sprint("done-", i)
		_, _, _ = s.Begin(ctx, "u", k)
		_ = s.Finish(ctx, "u", k, IdempotencyResponse{StatusCode: 200}, true)
		_, _, _ = s.Begin(ctx, "u", fmt.Sprint("orphan-", i)) // crashed handler
	}
	clk.advance(idemInflightTTL + time.Second)
	_, _, _ = s.Begin(ctx, "u", "new")
	if n := len(s.entries); n != 51 { // 50 cached responses (24h) + "new"
		t.Fatalf("after inflight TTL: %d entries, want 51 (orphaned reservations swept)", n)
	}
	clk.advance(idemResponseTTL)
	_, _, _ = s.Begin(ctx, "u", "newer")
	if n := len(s.entries); n != 1 {
		t.Fatalf("after response TTL: %d entries, want 1", n)
	}
}

// TestNotifyDedupSweepsExpired: per-execution markers and coalesce keys are
// reclaimed by the write-path sweep, but not more than once per sweepEvery.
func TestNotifyDedupSweepsExpired(t *testing.T) {
	ctx := context.Background()
	clk := newClock()
	d := NewNotifyDedup(clk.now)
	for i := range 20 {
		_ = d.MarkSent(ctx, fmt.Sprint("exec-", i), 10*time.Second)
		_, _ = d.Coalesce(ctx, fmt.Sprint("fp-", i), 10*time.Second)
	}
	clk.advance(30 * time.Second) // expired, but the last sweep was < sweepEvery ago
	_ = d.MarkSent(ctx, "a", time.Hour)
	if len(d.sent) != 21 {
		t.Fatalf("sweep ran before sweepEvery: %d sent markers", len(d.sent))
	}
	clk.advance(sweepEvery)
	if ok, _ := d.ClaimSent(ctx, "b", time.Hour); !ok {
		t.Fatal("claim should win")
	}
	if len(d.sent) != 2 || len(d.coalesce) != 0 {
		t.Fatalf("after sweep: %d sent, %d coalesce; want 2, 0", len(d.sent), len(d.coalesce))
	}
}

func TestRateLimiterSweepsLapsedWindows(t *testing.T) {
	ctx := context.Background()
	clk := newClock()
	r := NewRateLimiter(clk.now)

	// Many one-shot source IPs fill the map within one window.
	for i := 0; i < 100; i++ {
		_, _, _ = r.Allow(ctx, fmt.Sprintf("ip-%d", i), "auth", 5, time.Minute)
	}
	if len(r.windows) != 100 {
		t.Fatalf("windows = %d, want 100", len(r.windows))
	}

	// After the window lapses, a single new request triggers the amortized
	// sweep and reclaims every lapsed entry: the map must not keep growing.
	clk.advance(time.Minute + time.Second)
	_, _, _ = r.Allow(ctx, "ip-new", "auth", 5, time.Minute)
	if len(r.windows) != 1 {
		t.Fatalf("windows after sweep = %d, want 1", len(r.windows))
	}
}

// A forgotten org starts over: its next cycle is a first cycle again, with a
// fresh grace and a fresh sweep.
func TestFirstCyclesForgetStartsOver(t *testing.T) {
	f := NewFirstCycles()
	t0 := time.Unix(1000, 0)
	grace := 30 * time.Second
	if first, _, sweep := f.Begin("org", t0, grace); !first.Equal(t0) || sweep {
		t.Fatalf("first Begin = %v sweep %v", first, sweep)
	}
	if _, _, sweep := f.Begin("org", t0.Add(grace), grace); !sweep {
		t.Fatal("no sweep at the end of the grace")
	}
	if _, _, sweep := f.Begin("org", t0.Add(2*grace), grace); sweep {
		t.Fatal("swept twice")
	}
	f.Forget("org")
	t1 := t0.Add(time.Hour)
	first, reconcileAt, sweep := f.Begin("org", t1, grace)
	if !first.Equal(t1) || !reconcileAt.Equal(t1.Add(grace)) || sweep {
		t.Fatalf("after Forget: first %v reconcileAt %v sweep %v", first, reconcileAt, sweep)
	}
}
