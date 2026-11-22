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

