package schedulerapp

import (
	"context"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/runwisp/station-backend/internal/db/dbtest"
	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/msg"
	"github.com/runwisp/station-backend/internal/platform/memstate"
	"github.com/runwisp/station-backend/internal/services/scheduler/terminalize"
	"github.com/runwisp/station-backend/internal/testutil"
)

type stopRecorder struct{ cmds []msg.ExecutionStopCmd }

func (r *stopRecorder) Publish(_ context.Context, _ string, v any) error {
	r.cmds = append(r.cmds, v.(msg.ExecutionStopCmd))
	return nil
}

// A stop whose daemon stays away past the grace ends the row
// stopped/abandoned, not crashed (no retry, no failure alert), and the stop
// goes out again when the daemon reconnects still owning the run.
func TestStopSurvivesLongDisconnect(t *testing.T) {
	f := newLiveFixture(t)
	stops := &stopRecorder{}
	f.term = terminalize.New(terminalize.Deps{Concurrency: memstate.NewConcurrencyChecker(nil), Publisher: enqPublisher{}, Stops: stops, Clock: f.clock})
	dbtest.InsertExecution(t, f.db, map[string]any{
		"id": "s1", "status": "stopping", "runner_connection_id": "c1",
		"runner_connection_fingerprint": "fp-a", "daemon_acked_at": int64(500),
	})
	dbtest.InsertExecution(t, f.db, map[string]any{
		"id": "r1run", "status": "running", "runner_connection_id": "c1",
		"runner_connection_fingerprint": "fp-a", "daemon_acked_at": int64(500),
	})
	ctx := context.Background()
	if !afterDisconnectGrace(ctx, f.repos, testutil.LiveRegistry(), f.term, nil, slog.Default(),
		msg.RunnerDisconnectedEvent{OrgID: dbtest.OrgID, RunnerID: "r1", ConnectionID: "c1"}) {
		t.Fatal("disconnect reconciled nothing")
	}
	var reason string
	if err := f.db.QueryRowContext(ctx, `SELECT end_reason FROM executions WHERE org_id = $1 AND id = 's1'`, dbtest.OrgID).Scan(&reason); err != nil {
		t.Fatal(err)
	}
	if st := f.status(t, "s1"); st != "stopped" || reason != string(domain.EndReasonAbandoned) {
		t.Fatalf("stopping row ended %s/%s, want stopped/abandoned", st, reason)
	}

	fp := "fp-a"
	reg := testutil.LiveRegistry(domain.RunnerConnection{ID: "c2", RunnerID: "r1", OrgID: dbtest.OrgID, Fingerprint: &fp, ConnectedAt: time.UnixMilli(1000)})
	handleRunnerInventory(ctx, f.repos, reg, f.term, f.clock, slog.Default(),
		msg.RunnerInventoryEvent{OrgID: dbtest.OrgID, RunnerID: "r1", ConnectionID: "c2", ExecutionIDs: []string{"s1", "r1run"}})
	if len(stops.cmds) != 1 || stops.cmds[0].ExecutionID != "s1" || stops.cmds[0].ConnectionID != "c2" {
		t.Fatalf("stops = %+v, want one for s1 over c2 (a crashed run is not stopped)", stops.cmds)
	}
	var detail string
	if err := f.db.QueryRowContext(ctx, `SELECT detail FROM execution_events WHERE org_id = $1 AND execution_id = 's1' AND kind = 'stop-requested'`, dbtest.OrgID).Scan(&detail); err != nil {
		t.Fatalf("no stop-requested timeline entry for the resend: %v", err)
	}
	if !strings.Contains(detail, "resent") {
		t.Errorf("stop-requested detail = %q, want it to say the stop was resent", detail)
	}
}

// A run crashed connection-lost reads running again when its daemon
// reconnects still listing it, on the new connection, with its retry skipped.
func TestLostRunResumesOnReconnect(t *testing.T) {
	f := newLiveFixture(t)
	dbtest.InsertExecution(t, f.db, map[string]any{
		"id": "lost", "status": "crashed", "end_reason": "connection-lost", "finished_at": int64(900),
		"runner_connection_id": "c1", "runner_connection_fingerprint": "fp-a", "daemon_acked_at": int64(500),
	})
	dbtest.InsertExecution(t, f.db, map[string]any{
		"id": "retry", "status": "pending", "retry_of_execution_id": "lost", "retry_attempt": int64(1),
	})
	dbtest.InsertExecution(t, f.db, map[string]any{
		"id": "gone", "status": "crashed", "end_reason": "connection-lost", "finished_at": int64(900),
		"runner_connection_id": "c1", "runner_connection_fingerprint": "fp-a", "daemon_acked_at": int64(500),
	})
	ctx := context.Background()
	fp := "fp-a"
	reg := testutil.LiveRegistry(domain.RunnerConnection{ID: "c2", RunnerID: "r1", OrgID: dbtest.OrgID, Fingerprint: &fp, ConnectedAt: time.UnixMilli(1000)})
	if !handleRunnerInventory(ctx, f.repos, reg, f.term, f.clock, slog.Default(),
		msg.RunnerInventoryEvent{OrgID: dbtest.OrgID, RunnerID: "r1", ConnectionID: "c2", ExecutionIDs: []string{"lost"}}) {
		t.Fatal("inventory reported nothing done")
	}
	var conn string
	var finished *int64
	if err := f.db.QueryRowContext(ctx, `SELECT runner_connection_id, finished_at FROM executions WHERE org_id = $1 AND id = 'lost'`, dbtest.OrgID).Scan(&conn, &finished); err != nil {
		t.Fatal(err)
	}
	if st := f.status(t, "lost"); st != "running" || conn != "c2" || finished != nil {
		t.Fatalf("lost run = %s on %s finished %v, want running on c2, unfinished", st, conn, finished)
	}
	if st := f.status(t, "retry"); st != "skip" {
		t.Errorf("retry = %s, want skip (superseded)", st)
	}
	if st := f.status(t, "gone"); st != "crashed" {
		t.Errorf("unlisted lost run = %s, want it left crashed", st)
	}
}
