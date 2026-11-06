package stationapp

import (
	"context"
	"log/slog"
	"testing"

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
