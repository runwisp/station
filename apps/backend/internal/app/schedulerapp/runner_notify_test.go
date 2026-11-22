package schedulerapp

import (
	"context"
	"errors"
	"log/slog"
	"testing"
	"time"

	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/db/dbtest"
	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/msg"
	"github.com/runwisp/station-backend/internal/platform/memstate"
	"github.com/runwisp/station-backend/internal/platform/timex"
	"github.com/runwisp/station-backend/internal/services/scheduler/orgrepos"
)

func newTestRunnerNotifier(raised *[]msg.NotificationRaisedEvent) *runnerNotifier {
	return &runnerNotifier{
		raise: func(_ context.Context, ev msg.NotificationRaisedEvent) { *raised = append(*raised, ev) },
		flags: memstate.NewNotifyDedup(nil),
		clock: timex.NewFakeAt(time.Unix(1700000100, 0)),
		log:   slog.Default(),
	}
}

func disconnected() msg.RunnerDisconnectedEvent {
	return msg.RunnerDisconnectedEvent{
		OrgID: "org1", RunnerID: "box-1", ConnectionID: "c1",
		DisconnectedAt: time.Unix(1700000000, 0), // 100s before the fake now
	}
}

func TestRunnerNotifier_OfflineThenOnlinePairs(t *testing.T) {
	var got []msg.NotificationRaisedEvent
	rn := newTestRunnerNotifier(&got)
	ctx := context.Background()

	rn.offline(ctx, disconnected())
	if len(got) != 1 || got[0].Kind != string(domain.KindRunnerOffline) || got[0].RunnerID != "box-1" {
		t.Fatalf("offline raised = %+v", got)
	}
	// The title names the runner and the inbox shows when; a body would repeat them.
	if got[0].Detail != "" {
		t.Fatalf("offline detail should be empty: %q", got[0].Detail)
	}

	// Another node of the same outage (second disconnect event): silent.
	rn.offline(ctx, disconnected())
	if len(got) != 1 {
		t.Fatalf("duplicate offline raised: %d events", len(got))
	}

	rn.online(ctx, msg.RunnerConnectedEvent{OrgID: "org1", RunnerID: "box-1"}, false)
	if len(got) != 2 || got[1].Kind != string(domain.KindRunnerOnline) {
		t.Fatalf("online not raised: %+v", got)
	}

	// The flag is consumed: a later reconnect (no new outage) is silent.
	rn.online(ctx, msg.RunnerConnectedEvent{OrgID: "org1", RunnerID: "box-1"}, false)
	if len(got) != 2 {
		t.Fatalf("online raised twice for one outage: %d events", len(got))
	}
}

// A reconnect that was never preceded by an offline notification (flap inside
// the grace window, first-ever connect) must not raise runner.online.
func TestRunnerNotifier_OnlineWithoutOfflineIsSilent(t *testing.T) {
	var got []msg.NotificationRaisedEvent
	rn := newTestRunnerNotifier(&got)
	rn.online(context.Background(), msg.RunnerConnectedEvent{OrgID: "org1", RunnerID: "box-1"}, false)
	if len(got) != 0 {
		t.Fatalf("raised %+v", got)
	}
}

func TestRunnerNotifier_FlagsArePerRunner(t *testing.T) {
	var got []msg.NotificationRaisedEvent
	rn := newTestRunnerNotifier(&got)
	ctx := context.Background()
	rn.offline(ctx, disconnected())
	rn.online(ctx, msg.RunnerConnectedEvent{OrgID: "org1", RunnerID: "other"}, false)
	if len(got) != 1 {
		t.Fatalf("another runner's reconnect raised online: %+v", got)
	}
}

func TestRunnerNotifier_NilIsNoop(t *testing.T) {
	var rn *runnerNotifier
	rn.offline(context.Background(), disconnected())
	rn.online(context.Background(), msg.RunnerConnectedEvent{OrgID: "o", RunnerID: "r"}, false)
}

// ---------- reconcileDisconnect wiring ----------

// liveRegistry returns a registry with conns live.
func liveRegistry(conns ...domain.RunnerConnection) *memstate.ConnectionRegistry {
	reg := memstate.NewConnectionRegistry(memstate.ConnRegistryDeps{})
	for _, c := range conns {
		_ = reg.Register(context.Background(), c)
	}
	return reg
}

type failingOpener struct{}

func (failingOpener) Open(context.Context, string) (core.OrgDB, func(), error) {
	return nil, func() {}, errors.New("no org db in this test")
}

func reconcileWith(reg *memstate.ConnectionRegistry, grace time.Duration, rn *runnerNotifier) {
	repos := orgrepos.New(orgrepos.Deps{Opener: failingOpener{}, Clock: timex.System(), Logger: slog.Default()})
	reconcileDisconnect(context.Background(), repos, reg, nil, grace, rn, timex.System(), slog.Default(), disconnected())
}

func TestReconcileDisconnect_OfflineOnlyWhenStillGoneAfterGrace(t *testing.T) {
	t.Run("no live connection raises offline", func(t *testing.T) {
		var got []msg.NotificationRaisedEvent
		reconcileWith(liveRegistry(), time.Millisecond, newTestRunnerNotifier(&got))
		if len(got) != 1 || got[0].Kind != string(domain.KindRunnerOffline) {
			t.Fatalf("raised = %+v", got)
		}
	})
	t.Run("another cluster node still connected stays silent", func(t *testing.T) {
		var got []msg.NotificationRaisedEvent
		reg := liveRegistry(domain.RunnerConnection{ID: "c2", OrgID: "org1", RunnerID: "box-1"})
		reconcileWith(reg, time.Millisecond, newTestRunnerNotifier(&got))
		if len(got) != 0 {
			t.Fatalf("raised = %+v", got)
		}
	})
	t.Run("grace 0 has no liveness check so no alert", func(t *testing.T) {
		var got []msg.NotificationRaisedEvent
		reconcileWith(liveRegistry(), 0, newTestRunnerNotifier(&got))
		if len(got) != 0 {
			t.Fatalf("raised = %+v", got)
		}
	})
}

// runner.online does not depend on the in-memory flag store: after a restart
// (empty store) a runner whose last disconnect is older than the grace and that
// has no other live connection is announced back online. A connect within the
// grace of the last disconnect is a flap and stays silent.
func TestRunnerConnected_OnlineWithEmptyFlagStore(t *testing.T) {
	for _, tc := range []struct {
		name     string
		goneMs   int64 // how long before the connect the previous one closed
		wantKind string
	}{
		{"back after an outage", 5 * 60_000, string(domain.KindRunnerOnline)},
		{"flap inside the grace", 5_000, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newLiveFixture(t)
			dbtest.EnsureTask(t, f.db, "t1", "r1")
			now := f.clock.Now().UnixMilli()
			if _, err := f.db.ExecContext(t.Context(),
				`INSERT INTO runner_connections (org_id, id, runner_id, connected_at, disconnected_at, last_heartbeat)
				 VALUES ($1, 'c-old', 'r1', 1, $2, 1), ($1, 'c-new', 'r1', $3, NULL, $3)`,
				dbtest.OrgID, now-tc.goneMs, now); err != nil {
				t.Fatal(err)
			}
			var got []msg.NotificationRaisedEvent
			reg := liveRegistry(domain.RunnerConnection{ID: "c-new", OrgID: dbtest.OrgID, RunnerID: "r1"})
			handleRunnerConnected(context.Background(), f.repos, reg, newTestRunnerNotifier(&got), 30*time.Second, f.clock, slog.Default(),
				msg.RunnerConnectedEvent{OrgID: dbtest.OrgID, RunnerID: "r1", ConnectionID: "c-new"})
			if tc.wantKind == "" {
				if len(got) != 0 {
					t.Fatalf("raised %+v", got)
				}
				return
			}
			if len(got) != 1 || got[0].Kind != tc.wantKind {
				t.Fatalf("raised %+v, want one %s", got, tc.wantKind)
			}
		})
	}
}

// A runner that disconnected cleanly just before a restart lost its grace
// timer with the old process: the boot sweep alerts it once. One whose alert
// is already in the inbox is not alerted again.
func TestUnseenConnections_ClosedBeforeRestart(t *testing.T) {
	for _, tc := range []struct {
		name    string
		alerted bool
		want    int
	}{
		{"restart inside the grace alerts", false, 1},
		{"already alerted stays silent", true, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newLiveFixture(t)
			dbtest.EnsureTask(t, f.db, "t1", "r1")
			firstCycle := f.clock.Now().Add(-30 * time.Second)
			closedAt := firstCycle.Add(-10 * time.Second).UnixMilli()
			if _, err := f.db.ExecContext(t.Context(),
				`INSERT INTO runner_connections (org_id, id, runner_id, connected_at, disconnected_at, last_heartbeat)
				 VALUES ($1, 'c-old', 'r1', 1, 2, 1), ($1, 'c-last', 'r1', 3, $2, 3)`,
				dbtest.OrgID, closedAt); err != nil {
				t.Fatal(err)
			}
			if tc.alerted {
				if _, err := f.db.ExecContext(t.Context(),
					`INSERT INTO notifications (org_id, id, fingerprint, kind, severity, title, created_at, last_occurred_at, runner_id)
					 VALUES ($1, 'n1', 'runner.offline|r1|', 'runner.offline', 'error', 'r1 offline', $2, $2, 'r1')`,
					dbtest.OrgID, closedAt+30_000); err != nil {
					t.Fatal(err)
				}
			}
			var raised []msg.NotificationRaisedEvent
			rn := newTestRunnerNotifier(&raised)
			u := &unseenConnections{
				repos: f.repos, reg: liveRegistry(), term: f.term, rn: rn,
				grace: 30 * time.Second, clock: f.clock, log: slog.Default(),
			}
			// A retried sweep (the worker reruns one that errored) must not
			// alert twice.
			for range 2 {
				if err := u.sweep(context.Background(), dbtest.OrgID, firstCycle); err != nil {
					t.Fatal(err)
				}
			}
			if len(raised) != tc.want {
				t.Fatalf("raised %+v, want %d runner.offline", raised, tc.want)
			}
			if tc.want == 1 && (raised[0].Kind != string(domain.KindRunnerOffline) || raised[0].RunnerID != "r1") {
				t.Fatalf("raised %+v", raised)
			}
		})
	}
}
