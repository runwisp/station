package stationapp

import (
	"context"
	"log/slog"
	"testing"
	"time"

	"github.com/runwisp/station-backend/internal/db/dbtest"
	"github.com/runwisp/station-backend/internal/platform/timex"
)

func TestMain(m *testing.M) { dbtest.Main(m) }

func TestInstanceLease(t *testing.T) {
	ctx := context.Background()
	db := dbtest.Platform(t)
	clk := timex.NewFake()
	a := newInstanceLease(db, clk, slog.Default())
	b := newInstanceLease(db, clk, slog.Default())
	b.holder = "other"

	claim := func(l *instanceLease, want bool, step string) {
		t.Helper()
		got, err := l.claim(ctx)
		if err != nil || got != want {
			t.Fatalf("%s: claim = %v, %v; want %v", step, got, err, want)
		}
	}

	claim(a, true, "first claim inserts")
	claim(b, false, "live lease blocks a second station")
	clk.Advance(leaseTTL / 2)
	claim(a, true, "holder renews")
	clk.Advance(leaseTTL / 2)
	claim(b, false, "renewal pushed expiry out")
	clk.Advance(leaseTTL)
	claim(b, true, "expired lease is taken over")
	claim(a, false, "previous holder lost it")
	b.release()
	claim(a, true, "released lease is free at once")
}

// A gap between renewals counts as downtime when it's longer than a quick
// restart: after a stop, a crash, or a machine that slept, seen even before
// the first renewal after it.
func TestInstanceLeaseDowntime(t *testing.T) {
	ctx := context.Background()
	db := dbtest.Platform(t)
	clk := timex.NewFake()
	boot := func() *instanceLease {
		t.Helper()
		l := newInstanceLease(db, clk, slog.Default())
		if ok, err := l.claim(ctx); err != nil || !ok {
			t.Fatalf("claim = %v, %v", ok, err)
		}
		return l
	}
	want := func(l *instanceLease, from, until time.Time, step string) {
		t.Helper()
		gotFrom, gotUntil := l.downtime(clk.Now())
		if !gotFrom.Equal(from) || !gotUntil.Equal(until) {
			t.Fatalf("%s: downtime = %v to %v, want %v to %v", step, gotFrom, gotUntil, from, until)
		}
	}

	a := boot()
	want(a, time.Time{}, time.Time{}, "first boot")
	clk.Advance(10 * time.Second)
	a.release()
	clk.Advance(5 * time.Second)
	b := boot()
	want(b, time.Time{}, time.Time{}, "quick restart")

	stopped := clk.Now()
	b.release()
	clk.Advance(time.Hour)
	c := boot()
	started := clk.Now()
	want(c, stopped, started, "stopped for an hour")
	clk.Advance(10 * time.Second)
	c.release()
	c = boot()
	want(c, stopped, started, "kept over a quick restart")

	slept := clk.Now()
	clk.Advance(8 * time.Hour)
	want(c, slept, clk.Now(), "woke up, not renewed yet")
	if ok, err := c.claim(ctx); err != nil || !ok {
		t.Fatalf("renewal after sleep = %v, %v", ok, err)
	}
	want(c, slept, clk.Now(), "renewed after sleep")
}
