package memstate

import (
	"context"
	"slices"
	"testing"

	"github.com/runwisp/station-backend/internal/domain"
)

func TestFleetReads(t *testing.T) {
	ctx := context.Background()
	r := NewConnectionRegistry(ConnRegistryDeps{})
	for _, c := range []domain.RunnerConnection{
		{ID: "c1", OrgID: "o1", RunnerID: "a"},
		{ID: "c2", OrgID: "o1", RunnerID: "a"},
		{ID: "c3", OrgID: "o1", RunnerID: "b"},
		{ID: "c4", OrgID: "o2", RunnerID: "a"},
	} {
		if err := r.Register(ctx, c); err != nil {
			t.Fatal(err)
		}
	}
	online, _ := r.OnlineRunners(ctx, "o1")
	slices.Sort(online)
	if !slices.Equal(online, []string{"a", "b"}) {
		t.Errorf("OnlineRunners = %v, want [a b]", online)
	}

	report := func(conn, task string, running int) {
		st := domain.ServiceStatus{TaskID: task, RunningInstances: running}
		if err := r.SetServiceStatus(ctx, "o1", "a", domain.ServiceReporter{Key: conn, ConnectionID: conn}, st); err != nil {
			t.Fatal(err)
		}
	}
	report("c1", "web", 1)
	report("c2", "web", 0) // the same service on the second daemon still counts once
	report("c1", "worker", 0)
	if n, _ := r.RunningServices(ctx, "o1", "a"); n != 1 {
		t.Errorf("RunningServices = %d, want 1", n)
	}
	if n, _ := r.RunningServices(ctx, "o1", "b"); n != 0 {
		t.Errorf("RunningServices(b) = %d, want 0", n)
	}
}
