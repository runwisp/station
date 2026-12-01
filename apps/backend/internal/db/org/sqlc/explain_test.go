package orgsqlc

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/runwisp/station-backend/internal/db/dbtest"
)

func TestMain(m *testing.M) { dbtest.Main(m) }

// openOrgSchemaDB returns a fresh schema with every org migration applied.
func openOrgSchemaDB(t *testing.T) *sql.DB {
	t.Helper()
	return dbtest.Org(t)
}

// planNode is the part of an EXPLAIN (FORMAT JSON) node the scan detector
// reads.
type planNode struct {
	NodeType     string     `json:"Node Type"`
	RelationName string     `json:"Relation Name"`
	IndexName    string     `json:"Index Name"`
	IndexCond    string     `json:"Index Cond"`
	Plans        []planNode `json:"Plans"`
}

func (n planNode) walk(fn func(planNode)) {
	fn(n)
	for _, c := range n.Plans {
		c.walk(fn)
	}
}

// planOf returns the generic plan of query: the one Postgres would use for
// any parameter values, so it cannot lean on the NULLs bound here.
// enable_seqscan = off makes the planner take any index that can serve the
// query, even on these empty tables; a Seq Scan that remains means none can.
func planOf(t *testing.T, conn *sql.Conn, query string, nargs int) planNode {
	t.Helper()
	ctx := context.Background()
	if _, err := conn.ExecContext(ctx, "PREPARE q AS "+query); err != nil {
		t.Fatalf("prepare: %v", err)
	}
	// Only q: DEALLOCATE ALL would also drop the driver's cached statements.
	defer func() { _, _ = conn.ExecContext(ctx, "DEALLOCATE q") }()
	nulls := strings.TrimSuffix(strings.Repeat("NULL, ", nargs), ", ")
	explain := "EXPLAIN (FORMAT JSON) EXECUTE q"
	if nargs > 0 {
		explain += "(" + nulls + ")"
	}
	var raw string
	if err := conn.QueryRowContext(ctx, explain).Scan(&raw); err != nil {
		t.Fatalf("explain: %v", err)
	}
	var out []struct {
		Plan planNode `json:"Plan"`
	}
	if err := json.Unmarshal([]byte(raw), &out); err != nil || len(out) != 1 {
		t.Fatalf("decode plan %s: %v", raw, err)
	}
	return out[0].Plan
}

// seedPlanHistory gives the planner the shape it meets in production: a long
// terminal history (soft-deleted in part) with a small live set of pending,
// in-flight, retry and triggered rows, analyzed so the plans follow real
// selectivity instead of empty-table guesses.
var seedPlanHistory = []string{
	`INSERT INTO runners (org_id, id, concurrency_limit, updated_at) SELECT 'test-org', 'r' || g, 2, 0 FROM generate_series(1, 20) g`,
	`INSERT INTO tasks (org_id, id, runner_id, name, concurrency_limit, updated_at, execution_counter)
	 SELECT 'test-org', 't' || g, 'r' || (g % 20 + 1), 'task' || g, 1, 0, 100 FROM generate_series(1, 200) g`,
	`INSERT INTO executions (org_id, id, task_id, runner_id, runner_connection_id, status, triggered_by, updated_at,
	     task_counter, started_at, finished_at, created_at, dispatch_after, deleted_at, expected_terminal_by, ack_deadline,
	     retry_of_execution_id, triggered_by_execution_id)
	 SELECT 'test-org', lpad(g::text, 26, '0'), 't' || (g % 200 + 1), 'r' || ((g % 200 + 1) % 20 + 1), 'c' || (g % 7),
	     CASE WHEN g % 400 = 0 THEN 'pending' WHEN g % 401 = 0 THEN 'running' WHEN g % 402 = 0 THEN 'dispatched' ELSE 'ok' END,
	     'm', g, g / 200 + 1, g, g + 10, g,
	     CASE WHEN g % 400 = 0 THEN g END,
	     CASE WHEN g % 50 = 0 AND g % 400 <> 0 THEN g END,
	     CASE WHEN g % 401 = 0 THEN g END,
	     CASE WHEN g % 402 = 0 THEN g END,
	     CASE WHEN g % 997 = 0 THEN lpad((g - 1)::text, 26, '0') END,
	     CASE WHEN g % 991 = 0 THEN lpad((g - 1)::text, 26, '0') END
	 FROM generate_series(1, 20000) g`,
	`ANALYZE`,
}

// liveOnlyIndexes are partial indexes holding only live rows (pending,
// in-flight, trashed), never the kept history, so reading one whole is fine.
var liveOnlyIndexes = map[string]bool{
	"idx_executions_pending_due":   true,
	"idx_executions_ack_deadline":  true,
	"idx_executions_timeout_recon": true,
	"idx_executions_deleted":       true,
}

func isExecutionsIndex(name string) bool {
	return name == "executions_pkey" || strings.HasPrefix(name, "idx_executions_")
}

// TestHotQueriesNeverScanExecutions is the scan detector: every row read
// is DB work and history is kept forever, so a hot query whose
// plan walks the executions table gets slower every day. Each case explains
// the real generated query string, so a WHERE/ORDER BY edit that regresses
// the planner fails here.
//
// A read of a whole index is only tolerated for the partial live-only ones.
// want pins the index the query must use; cond, when set, a column its Index
// Cond must seek on (a seek on task_id alone still walks the task's whole
// history).
func TestHotQueriesNeverScanExecutions(t *testing.T) {
	db := openOrgSchemaDB(t)
	conn, err := db.Conn(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	for _, stmt := range append(seedPlanHistory, "SET enable_seqscan = off", "SET plan_cache_mode = force_generic_plan") {
		if _, err := conn.ExecContext(context.Background(), stmt); err != nil {
			t.Fatalf("%s: %v", stmt, err)
		}
	}
	cases := []struct {
		name  string
		query string
		nargs int
		want  string
		cond  string
	}{
		{"ListPendingDue", listPendingDue, 3, "idx_executions_pending_due", ""},
		// One statement, four executions subqueries: each must keep its index.
		{"WakeCandidates/dispatch_after", wakeCandidates, 1, "idx_executions_pending_due", ""},
		{"WakeCandidates/ack_deadline", wakeCandidates, 1, "idx_executions_ack_deadline", ""},
		{"WakeCandidates/run_timeout", wakeCandidates, 1, "idx_executions_timeout_recon", ""},
		{"WakeCandidates/oldest_deleted_at", wakeCandidates, 1, "idx_executions_deleted", ""},
		{"ListAckExpired", listAckExpired, 3, "idx_executions_ack_deadline", ""},
		{"ListRunningExpired", listRunningExpired, 3, "idx_executions_timeout_recon", ""},
		{"DeferOfflinePendingByRunner", deferOfflinePendingByRunner, 4, "idx_executions_runner_pending", "status"},
		{"ResetPendingDispatchAfter", resetPendingDispatchAfter, 4, "idx_executions_runner_pending", "status"},
		{"AdoptExecutionsByFingerprint", adoptExecutionsByFingerprint, 5, "idx_executions_runner_pending", "status"},
		{"CountPendingByRunnerTask", countPendingByRunnerTask, 3, "idx_executions_runner_pending", "status"},
		{"ListExpiredSoftDeleted", listExpiredSoftDeleted, 3, "idx_executions_deleted", ""},
		{"HardDeleteExecutionsByIDs", hardDeleteExecutionsByIDs, 3, "idx_executions_deleted", ""},
		{"GetExecutionByID", getExecutionByID, 2, "executions_pkey", ""},
		{"MarkExecutionDispatched", markExecutionDispatched, 8, "executions_pkey", ""},
		{"MarkExecutionTerminalIfActive", markExecutionTerminalIfActive, 14, "executions_pkey", ""},
		{"AttachExecutionLogArchive", attachExecutionLogArchive, 10, "executions_pkey", ""},
		{"StreamServiceExecutionLog", streamServiceExecutionLog, 3, "executions_pkey", ""},
		{"ActiveConcurrencyByRunner", activeConcurrencyByRunner, 1, "idx_executions_runner_pending", "status"},
		{"ActiveConcurrencyByTask", activeConcurrencyByTask, 1, "idx_executions_runner_pending", "status"},
		{"ListActiveByConnection", listActiveByConnection, 4, "idx_executions_runner_pending", "runner_connection_id"},
		{"LatestExecutionByTask", latestExecutionByTask, 2, "idx_executions_task", ""},
		{"OldestPendingByRunnerTask", oldestPendingByRunnerTask, 3, "idx_executions_runner_pending", "status"},
		{"FindPendingRetryChild", findPendingRetryChild, 2, "idx_executions_retry_of", ""},
		{"InsertExecutionPending", insertExecutionPending, 17, "tasks_pkey", ""},
		{"SoftDeleteExecutionsByRetention", softDeleteExecutionsByRetention, 6, "idx_executions_task_live", ""},
		// The child lookups Postgres runs per deleted row to enforce the two
		// self-referencing foreign keys (both SET NULL).
		{"RetryChildFK", `SELECT 1 FROM executions WHERE org_id = $1 AND retry_of_execution_id = $2`, 2, "idx_executions_retry_of", ""},
		{"TriggerChildFK", `SELECT 1 FROM executions WHERE org_id = $1 AND triggered_by_execution_id = $2`, 2, "idx_executions_triggered_by", ""},
		// Dashboard home: outcome counts bounded by a ULID id window, pending and
		// active via the partial and per-runner indexes.
		{"SummarizeExecutions", summarizeExecutions, 2, "executions_pkey", ""},
		{"RewindQueuedByRunner", rewindQueuedByRunner, 3, "idx_executions_runner_pending", "status"},
		{"ListOpenRunnerConnections", listOpenRunnerConnections, 2, "idx_executions_runner_pending", "runner_connection_id"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			plan := planOf(t, conn, c.query, c.nargs)
			found := false
			var nodes []string
			plan.walk(func(n planNode) {
				nodes = append(nodes, fmt.Sprintf("%s %s %s [%s]", n.NodeType, n.RelationName, n.IndexName, n.IndexCond))
				if n.NodeType == "Seq Scan" && n.RelationName == "executions" {
					t.Errorf("scans executions")
				}
				// enable_seqscan = off only moves the planner to walking a whole
				// index instead, which reads all history just the same.
				if isExecutionsIndex(n.IndexName) && n.IndexCond == "" && !liveOnlyIndexes[n.IndexName] {
					t.Errorf("walks all of %s without seeking", n.IndexName)
				}
				if n.IndexName == c.want && (c.cond == "" || strings.Contains(n.IndexCond, c.cond)) {
					found = true
				}
			})
			if !found {
				t.Errorf("plan lacks %s seeking on %q", c.want, c.cond)
			}
			if t.Failed() {
				t.Logf("plan:\n%s", strings.Join(nodes, "\n"))
			}
		})
	}
}
