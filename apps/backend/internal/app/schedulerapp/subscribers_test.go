package schedulerapp

import (
	"context"
	"database/sql"
	"log/slog"
	"testing"
	"time"

	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/db/dbtest"
	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/msg"
	"github.com/runwisp/station-backend/internal/platform/memstate"
	"github.com/runwisp/station-backend/internal/platform/timex"
	"github.com/runwisp/station-backend/internal/platform/wire"
	"github.com/runwisp/station-backend/internal/services/scheduler/orgrepos"
	"github.com/runwisp/station-backend/internal/services/scheduler/terminalize"
	"github.com/runwisp/station-backend/internal/services/scheduler/worker"
	"github.com/runwisp/station-backend/internal/testutil"
	"github.com/runwisp/station-backend/internal/testutil/orgfake"
	"github.com/runwisp/station-backend/internal/testutil/pubrec"
)

func TestMain(m *testing.M) { dbtest.Main(m) }

// ---------- handleEnqueue fakes ----------

// enqExecs embeds the interface so only the methods handleEnqueue touches
// need stubbing; anything else panics, which is the failure we want.
type enqExecs struct {
	worker.ExecutionRepo
	rows      map[string]domain.Execution
	inserted  []domain.Execution
	insertErr error
	ended     map[string]domain.EndReason
	events    []domain.ExecutionEvent
}

func (e *enqExecs) MarkPendingTerminal(_ context.Context, id string, _ domain.ExecutionStatus, reason domain.EndReason, _, _ time.Time) (int64, error) {
	if e.ended == nil {
		e.ended = map[string]domain.EndReason{}
	}
	e.ended[id] = reason
	return 1, nil
}

func (e *enqExecs) InsertExecutionEvent(_ context.Context, ev domain.ExecutionEvent) error {
	e.events = append(e.events, ev)
	return nil
}

func (e *enqExecs) GetExecutionByID(_ context.Context, id string) (domain.Execution, error) {
	row, ok := e.rows[id]
	if !ok {
		return domain.Execution{}, core.ErrNotFound
	}
	return row, nil
}

func (e *enqExecs) InsertExecutionPending(_ context.Context, exec domain.Execution) (domain.Execution, error) {
	if e.insertErr != nil {
		return domain.Execution{}, e.insertErr
	}
	e.inserted = append(e.inserted, exec)
	return exec, nil
}

type enqTasks struct {
	tasks map[string]domain.Task
}

func (t *enqTasks) GetRunnerByID(_ context.Context, id string) (domain.Runner, error) {
	return domain.Runner{ID: id, Enabled: true}, nil
}

func (t *enqTasks) GetTaskByRunnerName(_ context.Context, runnerID, name string) (domain.Task, error) {
	for _, task := range t.tasks {
		if task.RunnerID == runnerID && task.Name == name {
			return task, nil
		}
	}
	return domain.Task{}, core.ErrNotFound
}

func (t *enqTasks) GetTaskByID(_ context.Context, id string) (domain.Task, error) {
	task, ok := t.tasks[id]
	if !ok {
		return domain.Task{}, core.ErrNotFound
	}
	return task, nil
}

type enqInserter struct {
	execs *enqExecs
	full  bool // InsertCapped drops every row, as a queue at its cap
}

func (i *enqInserter) Insert(ctx context.Context, exec domain.Execution, _ domain.Task) (domain.Execution, error) {
	return i.execs.InsertExecutionPending(ctx, exec)
}

// InsertCapped is uncapped here; the cap itself is tested in retention.
func (i *enqInserter) InsertCapped(ctx context.Context, exec domain.Execution, task domain.Task) (domain.Execution, bool, error) {
	if i.full {
		return domain.Execution{}, false, nil
	}
	row, err := i.Insert(ctx, exec, task)
	return row, err == nil, err
}

type enqFactory struct{ bundle worker.OrgRepos }

func (f *enqFactory) Open(context.Context, string) (worker.OrgRepos, func(), error) {
	return f.bundle, func() {}, nil
}

func newEnqueueFixture() (*enqFactory, *enqExecs, *memstate.WakeIndex) {
	execs := &enqExecs{rows: map[string]domain.Execution{}}
	bundle := worker.OrgRepos{
		Tasks:      &enqTasks{tasks: map[string]domain.Task{"t1": {ID: "t1", RunnerID: "r1"}}},
		Executions: execs,
		Triggers:   orgfake.NewTaskRepo(),
		Inserter:   &enqInserter{execs: execs},
	}
	return &enqFactory{bundle: bundle}, execs, memstate.NewWakeIndex()
}

func encodeEnqueueCmd(t *testing.T, cmd msg.ExecutionEnqueueCmd) []byte {
	t.Helper()
	data, err := wire.Encode(cmd)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// ---------- handleEnqueue tests ----------

// TestHandleEnqueue_UsesAPIMintedExecutionID pins the fast Run-Now contract:
// the row is inserted under the ID the API returned to the dashboard, the
// wake is bumped, and the worker is nudged.
func TestHandleEnqueue_UsesAPIMintedExecutionID(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	repos, execs, wake := newEnqueueFixture()
	nudged := 0

	data := encodeEnqueueCmd(t, msg.ExecutionEnqueueCmd{
		OrgID:       "org1",
		ExecutionID: "01JX0000000000000000000000",
		TaskID:      "t1",
		TriggeredBy: "manual",
		RequestedAt: now,
		UserID:      "user-1",
	})
	if err := handleEnqueue(context.Background(), data, repos, wake, func() { nudged++ },
		timex.NewFakeAt(now), slog.Default()); err != nil {
		t.Fatalf("handleEnqueue: %v", err)
	}
	if len(execs.inserted) != 1 || execs.inserted[0].ID != "01JX0000000000000000000000" {
		t.Fatalf("inserted = %+v, want one row with the API-minted ID", execs.inserted)
	}
	if u := execs.inserted[0].TriggeredByUserID; u == nil || *u != "user-1" {
		t.Errorf("TriggeredByUserID = %v, want user-1 (carried on the insert)", u)
	}
	if _, ok := wake.Score("org1"); !ok {
		t.Error("enqueue did not bump org1's wake")
	}
	if nudged != 1 {
		t.Errorf("nudged = %d, want 1", nudged)
	}
}

// A manual run the queue cap drops still gets a row under the ID the API
// returned, ended skipped/queue-limit and never dispatched, so the run page
// the dashboard opens explains the drop instead of answering 404.
func TestHandleEnqueue_QueueCapDropKeepsSkippedRow(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	repos, execs, wake := newEnqueueFixture()
	repos.bundle.Inserter.(*enqInserter).full = true

	data := encodeEnqueueCmd(t, msg.ExecutionEnqueueCmd{
		OrgID: "org1", ExecutionID: "01JX0000000000000000000002", TaskID: "t1",
		TriggeredBy: "manual", RequestedAt: now,
	})
	if err := handleEnqueue(context.Background(), data, repos, wake, nil,
		timex.NewFakeAt(now), slog.Default()); err != nil {
		t.Fatalf("handleEnqueue: %v", err)
	}
	if len(execs.inserted) != 1 || execs.inserted[0].ID != "01JX0000000000000000000002" ||
		execs.inserted[0].DispatchAfter == nil || !execs.inserted[0].DispatchAfter.After(now) {
		t.Fatalf("inserted = %+v, want the API's row held back from dispatch", execs.inserted)
	}
	if execs.ended["01JX0000000000000000000002"] != domain.EndReasonQueueLimit || len(execs.events) != 1 {
		t.Errorf("ended = %v events = %d, want skipped/queue-limit with one timeline entry", execs.ended, len(execs.events))
	}
	// The skip may have triggered other tasks' runs.
	if _, ok := wake.Score("org1"); !ok {
		t.Error("wake not bumped")
	}
}

// TestHandleEnqueue_DedupsRedelivery pins the redelivery guard: when the row
// for the cmd's ExecutionID already exists (a lost ack), the cmd is
// ack-and-dropped: no second insert under a fresh ULID, no wake bump.
func TestHandleEnqueue_DedupsRedelivery(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	repos, execs, wake := newEnqueueFixture()
	execs.rows["01JX0000000000000000000000"] = domain.Execution{ID: "01JX0000000000000000000000"}

	data := encodeEnqueueCmd(t, msg.ExecutionEnqueueCmd{
		OrgID:       "org1",
		ExecutionID: "01JX0000000000000000000000",
		TaskID:      "t1",
		TriggeredBy: "manual",
		RequestedAt: now,
	})
	if err := handleEnqueue(context.Background(), data, repos, wake, nil,
		timex.NewFakeAt(now), slog.Default()); err != nil {
		t.Fatalf("handleEnqueue: %v", err)
	}
	if len(execs.inserted) != 0 {
		t.Fatalf("redelivery inserted a duplicate row: %+v", execs.inserted)
	}
	if _, ok := wake.Score("org1"); ok {
		t.Error("redelivery bumped the wake")
	}
}

// TestHandleEnqueue_MintsIDForCmdWithoutID pins that a cmd without an
// ExecutionID still inserts, under a fresh ULID.
func TestHandleEnqueue_MintsIDForCmdWithoutID(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	repos, execs, wake := newEnqueueFixture()

	data := encodeEnqueueCmd(t, msg.ExecutionEnqueueCmd{
		OrgID:       "org1",
		TaskID:      "t1",
		TriggeredBy: "manual",
		RequestedAt: now,
	})
	if err := handleEnqueue(context.Background(), data, repos, wake, nil,
		timex.NewFakeAt(now), slog.Default()); err != nil {
		t.Fatalf("handleEnqueue: %v", err)
	}
	if len(execs.inserted) != 1 || execs.inserted[0].ID == "" {
		t.Fatalf("inserted = %+v, want one row with a scheduler-minted ULID", execs.inserted)
	}
	if _, ok := wake.Score("org1"); !ok {
		t.Error("enqueue did not bump org1's wake")
	}
}

// TestHandleEnqueue_ConflictAcksAndDrops pins the poison-message guard: an
// insert that hits the (task_id, idempotency_key) unique index can never
// succeed on redelivery, so the cmd must be acked (nil), not NAK-looped.
func TestHandleEnqueue_ConflictAcksAndDrops(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	repos, execs, wake := newEnqueueFixture()
	execs.insertErr = core.ErrConflict

	data := encodeEnqueueCmd(t, msg.ExecutionEnqueueCmd{
		OrgID:          "org1",
		ExecutionID:    "01JX0000000000000000000001",
		TaskID:         "t1",
		TriggeredBy:    "manual",
		IdempotencyKey: "user-key",
		RequestedAt:    now,
	})
	if err := handleEnqueue(context.Background(), data, repos, wake, nil,
		timex.NewFakeAt(now), slog.Default()); err != nil {
		t.Fatalf("conflict must ack-and-drop, got err: %v", err)
	}
	if len(execs.inserted) != 0 {
		t.Errorf("inserted = %+v, want none", execs.inserted)
	}
}

// ---------- runner connect / disconnect against a real org schema ----------

type dbOpener struct{ db *sql.DB }

func (o dbOpener) Open(context.Context, string) (core.OrgDB, func(), error) {
	return o.db, func() {}, nil
}

// liveFixture is an org schema plus the scheduler pieces the runner
// connect/disconnect handlers use.
type liveFixture struct {
	db    *sql.DB
	repos *orgrepos.Factory
	term  *terminalize.Terminalizer
	clock timex.Clock
}

func newLiveFixture(t *testing.T) liveFixture {
	db := dbtest.Org(t)
	clock := timex.NewFakeAt(time.UnixMilli(1_000_000))
	return liveFixture{
		db:    db,
		repos: orgrepos.New(orgrepos.Deps{Opener: dbOpener{db}, Clock: clock, Logger: slog.Default()}),
		term:  terminalize.New(terminalize.Deps{Concurrency: memstate.NewConcurrencyChecker(nil), Publisher: &pubrec.Publisher{}, Clock: clock}),
		clock: clock,
	}
}

func (f liveFixture) status(t *testing.T, id string) string {
	t.Helper()
	var st string
	if err := f.db.QueryRowContext(t.Context(), `SELECT status FROM executions WHERE org_id = $1 AND id = $2`, dbtest.OrgID, id).Scan(&st); err != nil {
		t.Fatal(err)
	}
	return st
}

// A daemon that reconnects takes its running executions to the new connection,
// so the old connection's disconnect reconcile leaves them alone; once the new
// connection is gone too, they are crashed. Another daemon's rows stay put.
func TestRunnerReconnect_AdoptsThenSecondDisconnectCrashes(t *testing.T) {
	f := newLiveFixture(t)
	for _, row := range []struct{ id, status, conn, fp string }{
		{"e1", "running", "c1", "fp-a"},
		{"e2", "dispatched", "c1", "fp-a"},
		{"other", "running", "c9", "fp-b"},
	} {
		dbtest.InsertExecution(t, f.db, map[string]any{
			"id": row.id, "status": row.status, "runner_connection_id": row.conn,
			"runner_connection_fingerprint": row.fp,
		})
	}
	ctx := context.Background()
	fp := "fp-a"
	reg := testutil.LiveRegistry(domain.RunnerConnection{ID: "c2", OrgID: dbtest.OrgID, RunnerID: "r1", Fingerprint: &fp})
	handleRunnerConnected(ctx, f.repos, reg, nil, 0, f.clock, slog.Default(),
		msg.RunnerConnectedEvent{OrgID: dbtest.OrgID, RunnerID: "r1", ConnectionID: "c2", Fingerprint: fp})

	gone := func(conn string) bool {
		return afterDisconnectGrace(ctx, f.repos, reg, f.term, nil, slog.Default(),
			msg.RunnerDisconnectedEvent{OrgID: dbtest.OrgID, RunnerID: "r1", ConnectionID: conn})
	}
	if gone("c1") {
		t.Fatal("old connection's reconcile crashed rows the daemon took along")
	}
	for _, id := range []string{"e1", "e2"} {
		if st := f.status(t, id); st == "crashed" {
			t.Fatalf("%s crashed after its daemon reconnected", id)
		}
	}
	if !gone("c2") {
		t.Fatal("second disconnect reconciled nothing")
	}
	for id, want := range map[string]string{"e1": "crashed", "e2": "crashed", "other": "running"} {
		if st := f.status(t, id); st != want {
			t.Errorf("%s status = %s, want %s", id, st, want)
		}
	}
}

// The connections this process never saw are reconciled once the grace from
// the org's first cycle is over: one left open by an earlier run is closed at
// the first cycle, its executions crashed, and its runner, still gone, raises
// runner.offline although the flag store started empty. A connection live in
// the registry is left alone.
func TestUnseenConnections_CrashedAfterGraceLiveKept(t *testing.T) {
	f := newLiveFixture(t)
	dbtest.InsertExecution(t, f.db, map[string]any{"id": "e1", "status": "running", "runner_connection_id": "c-old"})
	dbtest.InsertExecution(t, f.db, map[string]any{"id": "e2", "status": "running", "runner_connection_id": "c-live", "task_id": "t2", "runner_id": "r2"})
	if _, err := f.db.ExecContext(t.Context(),
		`INSERT INTO runner_connections (org_id, id, runner_id, connected_at, last_heartbeat)
		 VALUES ($1, 'c-old', 'r1', 5, 5), ($1, 'c-live', 'r2', 6, 6)`, dbtest.OrgID); err != nil {
		t.Fatal(err)
	}
	var raised []msg.NotificationRaisedEvent
	firstCycle := f.clock.Now().Add(-30 * time.Second)
	u := &unseenConnections{
		repos: f.repos, reg: testutil.LiveRegistry(domain.RunnerConnection{ID: "c-live", OrgID: dbtest.OrgID, RunnerID: "r2"}),
		term: f.term, rn: newTestRunnerNotifier(&raised), grace: 30 * time.Second, clock: f.clock, log: slog.Default(), started: firstCycle,
	}
	if err := u.sweep(context.Background(), dbtest.OrgID, firstCycle); err != nil {
		t.Fatal(err)
	}

	for id, want := range map[string]string{"e1": "crashed", "e2": "running"} {
		if st := f.status(t, id); st != want {
			t.Errorf("%s status = %s, want %s", id, st, want)
		}
	}
	closedAt := map[string]sql.NullInt64{}
	for _, id := range []string{"c-old", "c-live"} {
		var at sql.NullInt64
		if err := f.db.QueryRowContext(t.Context(), `SELECT disconnected_at FROM runner_connections WHERE org_id = $1 AND id = $2`, dbtest.OrgID, id).Scan(&at); err != nil {
			t.Fatal(err)
		}
		closedAt[id] = at
	}
	if at := closedAt["c-old"]; !at.Valid || at.Int64 != firstCycle.UnixMilli() {
		t.Errorf("c-old disconnected_at = %v, want the first cycle %d", at, firstCycle.UnixMilli())
	}
	if closedAt["c-live"].Valid {
		t.Errorf("live connection closed: %v", closedAt["c-live"])
	}
	if len(raised) != 1 || raised[0].Kind != string(domain.KindRunnerOffline) || raised[0].RunnerID != "r1" {
		t.Errorf("raised = %+v, want one runner.offline for r1", raised)
	}
}

// A connection this process had, dropped just before the org's sweep, is still
// inside its own grace: its disconnect event reconciles it, so the sweep must
// neither crash its runs nor call its runner offline. One that closed before
// the first cycle is past its grace by now, and so is swept.
func TestUnseenConnections_LeavesOwnConnectionItsGrace(t *testing.T) {
	const grace = 30 * time.Second
	for _, tc := range []struct {
		name      string
		connected time.Duration // from the start of the process
		closed    any           // likewise; nil: the row isn't stamped yet
		want      string
	}{
		{"closed just now", time.Second, 31 * time.Second, "running"},
		{"closing, row not stamped yet", time.Second, nil, "running"},
		{"closed before the first cycle", time.Second, 1500 * time.Millisecond, "crashed"},
		{"another process's, stamped by a clock ahead", -time.Hour, 3 * time.Second, "crashed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newLiveFixture(t)
			dbtest.InsertExecution(t, f.db, map[string]any{"id": "e1", "status": "running", "runner_connection_id": "c1"})
			firstCycle := f.clock.Now().Add(-grace)
			started := firstCycle.Add(-2 * time.Second)
			var closed any
			if d, ok := tc.closed.(time.Duration); ok {
				closed = started.Add(d).UnixMilli()
			}
			if _, err := f.db.ExecContext(t.Context(),
				`INSERT INTO runner_connections (org_id, id, runner_id, connected_at, disconnected_at, last_heartbeat)
				 VALUES ($1, 'c1', 'r1', $2, $3, $2)`,
				dbtest.OrgID, started.Add(tc.connected).UnixMilli(), closed); err != nil {
				t.Fatal(err)
			}
			var raised []msg.NotificationRaisedEvent
			u := &unseenConnections{
				repos: f.repos, reg: testutil.LiveRegistry(), term: f.term, rn: newTestRunnerNotifier(&raised),
				grace: grace, clock: f.clock, log: slog.Default(), started: started,
			}
			if err := u.sweep(context.Background(), dbtest.OrgID, firstCycle); err != nil {
				t.Fatal(err)
			}
			if st := f.status(t, "e1"); st != tc.want {
				t.Errorf("status = %s, want %s", st, tc.want)
			}
			if tc.want == "running" && len(raised) != 0 {
				t.Errorf("raised %+v for a runner inside its grace", raised)
			}
		})
	}
}

// A runner deleted on purpose is not "offline": no alert for it.
func TestDeletedRunnerRaisesNoOfflineAlert(t *testing.T) {
	f := newLiveFixture(t)
	var raised []msg.NotificationRaisedEvent
	rn := newTestRunnerNotifier(&raised)
	ev := msg.RunnerDisconnectedEvent{OrgID: dbtest.OrgID, RunnerID: "r1", ConnectionID: "c1"}
	ev.Reason = msg.DisconnectReasonRunnerDeleted
	afterDisconnectGrace(context.Background(), f.repos, testutil.LiveRegistry(), f.term, rn, slog.Default(), ev)
	if len(raised) != 0 {
		t.Fatalf("raised %v for a deleted runner", raised)
	}
	ev.Reason = "ping-timeout"
	afterDisconnectGrace(context.Background(), f.repos, testutil.LiveRegistry(), f.term, rn, slog.Default(), ev)
	if len(raised) != 1 {
		t.Fatalf("raised %d alerts for a dropped runner, want 1", len(raised))
	}
}

// A reconnected daemon's inventory crashes the rows it acknowledged earlier
// but no longer lists. Rows it lists, rows not acknowledged yet, rows
// acknowledged on the new connection and another daemon's rows are kept.
func TestRunnerInventory_CrashesUnlistedRows(t *testing.T) {
	f := newLiveFixture(t)
	for _, row := range []struct {
		id, status, conn, fp string
		acked                any
	}{
		{"lost", "running", "c1", "fp-a", int64(500)},
		{"listed", "running", "c1", "fp-a", int64(500)},
		{"unacked", "dispatched", "c1", "fp-a", nil},
		{"fresh", "running", "c2", "fp-a", int64(2000)},
		{"other", "running", "c9", "fp-b", int64(500)},
	} {
		dbtest.InsertExecution(t, f.db, map[string]any{
			"id": row.id, "status": row.status, "runner_connection_id": row.conn,
			"runner_connection_fingerprint": row.fp, "daemon_acked_at": row.acked,
		})
	}
	fp := "fp-a"
	reg := testutil.LiveRegistry(domain.RunnerConnection{ID: "c2", RunnerID: "r1", OrgID: dbtest.OrgID, Fingerprint: &fp, ConnectedAt: time.UnixMilli(1000)})
	ev := msg.RunnerInventoryEvent{OrgID: dbtest.OrgID, RunnerID: "r1", ConnectionID: "c2", ExecutionIDs: []string{"listed"}}
	if !handleRunnerInventory(context.Background(), f.repos, reg, f.term, f.clock, slog.Default(), ev) {
		t.Fatal("inventory crashed nothing")
	}
	for id, want := range map[string]string{"lost": "crashed", "listed": "running", "unacked": "dispatched", "fresh": "running", "other": "running"} {
		if st := f.status(t, id); st != want {
			t.Errorf("%s status = %s, want %s", id, st, want)
		}
	}
}

func (*enqTasks) ListExpiredTrashedTasks(context.Context, int64, int) ([]string, []string, error) {
	return nil, nil, nil
}
func (*enqTasks) HardDeleteTrashedTasks(context.Context, []string, int64) error { return nil }
