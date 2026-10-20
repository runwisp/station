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
)

func TestMain(m *testing.M) { dbtest.Main(m) }

// ---------- handleEnqueue fakes ----------

type enqPublisher struct{}

func (enqPublisher) Publish(context.Context, string, any) error { return nil }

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
	if _, ok := wake.Score("org1"); ok {
		t.Error("wake bumped, want none")
	}
}

// TestHandleEnqueue_DedupsRedelivery pins the redelivery guard: when the row
// for the cmd's ExecutionID already exists (a lost ack), the cmd is
// ack-and-dropped: no second insert under a fresh ULID, no wake bump.
func TestHandleEnqueue_DedupsRedelivery(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	repos, execs, wake := newEnqueueFixture()
	execs.rows["01JX0000000000000000000000"] = domain.Execution{ID: "01JX0000000000000000000000"}

