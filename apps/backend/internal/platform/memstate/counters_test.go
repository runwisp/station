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

