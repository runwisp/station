package memstate

import (
	"context"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/runwisp/station-backend/internal/domain"
)

// Two daemons serving one runner keep their own reports; the read combines
// them, labels the instances by daemon, and drops a daemon whose connection
// closed (its snapshot goes with it; there is no separate expiry).
func TestServiceStatusPerDaemon(t *testing.T) {
	ctx := context.Background()
	clk := newClock()
	reg := NewConnectionRegistry(ConnRegistryDeps{TTL: time.Minute, Now: clk.now})
	for _, c := range []string{"a", "b"} {
		if err := reg.Register(ctx, domain.RunnerConnection{ID: "c-" + c, OrgID: "o", RunnerID: "r", ConnectedAt: clk.now()}); err != nil {
			t.Fatal(err)
		}
		_ = reg.SetSystemStats(ctx, "o", "r", domain.SystemStats{ConnectionID: "c-" + c, Host: c + "-host"})
	}
	report := func(key string, state domain.ServiceState, running int) {
		t.Helper()
		st := domain.ServiceStatus{TaskID: "svc", State: state, DesiredInstances: 1, RunningInstances: running,
			Instances: []domain.ServiceInstanceStatus{{Index: 0}}}
		if err := reg.SetServiceStatus(ctx, "o", "r", domain.ServiceReporter{Key: key, ConnectionID: "c-" + key}, st); err != nil {
			t.Fatal(err)
		}
	}
	report("a", domain.ServiceStateRunning, 1)
	clk.advance(30 * time.Second)
	report("b", domain.ServiceStateFatal, 0)

	st, ok, _ := reg.GetServiceStatus(ctx, "o", "r", "svc")
	if !ok || st.State != domain.ServiceStateFatal || st.DesiredInstances != 2 || st.RunningInstances != 1 || len(st.Daemons) != 2 {
		t.Fatalf("combined = %+v", st)
	}
	if st.Instances[0].Daemon != "a-host" || st.Instances[1].Daemon != "b-host" {
		t.Fatalf("instances = %+v", st.Instances)
	}

	report("b", domain.ServiceStateRunning, 1)
	if st, _, _ = reg.GetServiceStatus(ctx, "o", "r", "svc"); st.State != domain.ServiceStateRunning {
		t.Fatalf("agreeing daemons = %s, want running", st.State)
	}

	for _, c := range []string{"c-a", "c-b"} {
		_ = reg.Heartbeat(ctx, domain.RunnerConnection{ID: c, OrgID: "o", RunnerID: "r"})
	}
	clk.advance(45 * time.Second) // an old report of a live connection stays
	if st, _, _ = reg.GetServiceStatus(ctx, "o", "r", "svc"); len(st.Daemons) != 2 {
		t.Fatalf("after 75s = %+v, want both daemons", st)
	}

	_ = reg.Unregister(ctx, "o", "r", "c-a", "closed")
	st, ok, _ = reg.GetServiceStatus(ctx, "o", "r", "svc")
	if !ok || len(st.Daemons) != 1 || st.DesiredInstances != 1 || st.Instances[0].Daemon != "" {
		t.Fatalf("after a's disconnect = %+v", st)
	}

	// The last daemon saying removed leaves no status at all.
	report("b", domain.ServiceStateRemoved, 0)
	if st, ok, _ = reg.GetServiceStatus(ctx, "o", "r", "svc"); ok {
		t.Fatalf("after removed = %+v, want none", st)
	}
}

// Daemons are labelled by hostname; two on one host get a piece of their
// fingerprint so they stay apart, and one that hasn't pinged yet reads as its
// fingerprint.
func TestServiceStatusDaemonLabels(t *testing.T) {
	ctx := context.Background()
	reg := NewConnectionRegistry(ConnRegistryDeps{})
	for _, c := range []struct{ id, host string }{{"c-1", "web"}, {"c-2", "web"}, {"c-3", ""}} {
		if err := reg.Register(ctx, domain.RunnerConnection{ID: c.id, OrgID: "o", RunnerID: "r"}); err != nil {
			t.Fatal(err)
		}
		_ = reg.SetSystemStats(ctx, "o", "r", domain.SystemStats{ConnectionID: c.id, Host: c.host})
	}
	for i, fp := range []string{"fp-aaaa111111", "fp-bbbb222222", "fp-cccc333333"} {
		st := domain.ServiceStatus{TaskID: "svc", Instances: []domain.ServiceInstanceStatus{{Index: 0}}}
		if err := reg.SetServiceStatus(ctx, "o", "r", domain.ServiceReporter{Key: fp, ConnectionID: fmt.Sprintf("c-%d", i+1)}, st); err != nil {
			t.Fatal(err)
		}
	}
	st, _, _ := reg.GetServiceStatus(ctx, "o", "r", "svc")
	var got []string
	for _, in := range st.Instances {
		got = append(got, in.Daemon)
	}
	if want := []string{"web (111111)", "web (222222)", "fp-cccc333333"}; !slices.Equal(got, want) {
		t.Fatalf("labels = %q, want %q", got, want)
	}
}

// A connection's snapshots go when it does, even of a service nobody reads.
func TestServiceStatusDroppedOnUnregister(t *testing.T) {
	ctx := context.Background()
	clk := newClock()
	reg := NewConnectionRegistry(ConnRegistryDeps{TTL: time.Minute, Now: clk.now})
	for _, c := range []string{"c-a", "c-b"} {
		if err := reg.Register(ctx, domain.RunnerConnection{ID: c, OrgID: "o", RunnerID: "r", ConnectedAt: clk.now()}); err != nil {
			t.Fatal(err)
		}
		for i := range 3 {
			st := domain.ServiceStatus{TaskID: fmt.Sprintf("%s-ghost-%d", c, i), State: domain.ServiceStateRunning}
			if err := reg.SetServiceStatus(ctx, "o", "r", domain.ServiceReporter{Key: c, ConnectionID: c}, st); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := reg.Unregister(ctx, "o", "r", "c-a", "closed"); err != nil {
		t.Fatal(err)
	}
	reg.mu.Lock()
	n := len(reg.svcStatus)
	reg.mu.Unlock()
	if n != 3 {
		t.Fatalf("snapshots kept = %d, want only c-b's 3", n)
	}
}
