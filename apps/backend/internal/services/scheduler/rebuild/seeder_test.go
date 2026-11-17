package rebuild

import (
	"context"
	"errors"
	"log/slog"
	"testing"
	"time"

	"github.com/runwisp/station-backend/internal/platform/memstate"
	"github.com/runwisp/station-backend/internal/platform/timex"
)

type fakeLister struct {
	ids    []string
	err    error
	called chan struct{} // signalled on each call when set
}

func (f *fakeLister) ListActiveOrganizationIDs(context.Context) ([]string, error) {
	if f.called != nil {
		select {
		case f.called <- struct{}{}:
		default:
		}
	}
	return f.ids, f.err
}

func TestSeeder_SeedEnsuresMembers(t *testing.T) {
	wake := memstate.NewWakeIndex()
	s := &Seeder{
		Orgs:  &fakeLister{ids: []string{"org1", "org2"}},
		Wake:  wake,
		Clock: timex.NewFakeAt(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)),
	}
	s.seed(context.Background(), slog.Default())
	for _, org := range []string{"org1", "org2"} {
		if _, ok := wake.Score(org); !ok {
			t.Errorf("%s not seeded", org)
		}
	}
}

func TestSeeder_SeedListErrorSkipsEnsure(t *testing.T) {
	wake := memstate.NewWakeIndex()
	s := &Seeder{
		Orgs:  &fakeLister{ids: []string{"org1"}, err: errors.New("down")},
		Wake:  wake,
		Clock: timex.NewFakeAt(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)),
	}
	s.seed(context.Background(), slog.Default())
	if _, ok := wake.Score("org1"); ok {
		t.Error("EnsureMembers must not run on a list error")
	}
}

func TestSeeder_RunStopsOnContextCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	s := &Seeder{
		Orgs:  &fakeLister{ids: []string{"org1"}},
		Wake:  memstate.NewWakeIndex(),
		Clock: timex.NewFakeAt(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)),
	}
	if err := s.Run(ctx); err != nil {
		t.Errorf("Run on cancelled ctx = %v want nil", err)
	}
}

// The wake index is empty after a boot, so the first pass runs at once. The
// fake clock never advances, so only an immediate pass can be observed.
func TestSeeder_FirstPassIsImmediate(t *testing.T) {
	orgs := &fakeLister{ids: []string{"org1"}, called: make(chan struct{}, 1)}
	s := &Seeder{
		Orgs:  orgs,
		Wake:  memstate.NewWakeIndex(),
		Clock: timex.NewFakeAt(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)),
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { _ = s.Run(ctx) }()
	select {
	case <-orgs.called:
	case <-time.After(5 * time.Second):
		t.Fatal("TIMEOUT: seeder did not seed immediately")
	}
}
