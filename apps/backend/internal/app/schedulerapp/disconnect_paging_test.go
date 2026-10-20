package schedulerapp

import (
	"context"
	"fmt"
	"log/slog"
	"testing"

	"github.com/runwisp/station-backend/internal/db/dbtest"
	"github.com/runwisp/station-backend/internal/msg"
)

// A connection can own more runs than one page (a runner without a
// concurrency limit); the disconnect reconcile ends them all, since nothing
// else ends a run without a timeout.
func TestDisconnectReconcilesPastOnePage(t *testing.T) {
	f := newLiveFixture(t)
	n := maxDisconnectReap + 44
	for i := range n {
		dbtest.InsertExecution(t, f.db, map[string]any{
			"id": fmt.Sprintf("run%03d", i), "status": "running", "runner_connection_id": "c1",
			"runner_connection_fingerprint": "fp-a", "daemon_acked_at": int64(500),
		})
	}
	ctx := context.Background()
	if !handleRunnerDisconnected(ctx, f.repos, f.term, slog.Default(),
		msg.RunnerDisconnectedEvent{OrgID: dbtest.OrgID, RunnerID: "r1", ConnectionID: "c1"}) {
		t.Fatal("disconnect reconciled nothing")
	}
	var left int
	if err := f.db.QueryRowContext(ctx, `SELECT count(*) FROM executions WHERE org_id = $1 AND status = 'running'`, dbtest.OrgID).Scan(&left); err != nil {
		t.Fatal(err)
	}
	if left != 0 {
		t.Errorf("%d of %d runs still running after the disconnect reconcile", left, n)
	}
}
