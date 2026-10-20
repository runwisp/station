package statewriter

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/platform/eventbus"
	"github.com/runwisp/station-backend/internal/platform/memstate"
	"github.com/runwisp/station-backend/internal/platform/timex"
	"github.com/runwisp/station-backend/internal/services/scheduler/terminalize"
	"github.com/runwisp/station-backend/internal/services/scheduler/triggers"
)

type testExecRepo struct {
	parent          domain.Execution
	terminal        []domain.ExecutionStatus
	terminalReasons []domain.EndReason
	inserted        []domain.Execution
	events          []domain.ExecutionEvent
	acked           []string
	running         []string
	stopping        []string
	attached        []string
	// terminalCalls counts every MarkExecutionTerminalIfActive call, won or lost.
	terminalCalls int
	// pendingChild (optional) is the pending retry child FindPendingRetryChild
	// returns for r.parent. skipped records MarkPendingTerminal calls so the
	// zombie-cancel path can be asserted.
	pendingChild *domain.Execution
	skipped      []skipCall
	// beforeTerminal (optional) runs at the start of
	// MarkExecutionTerminalIfActive, to stage a writer winning the race.
	beforeTerminal func()
}

type skipCall struct {
	id     string
	reason domain.EndReason
}

func (r *testExecRepo) GetExecutionByID(_ context.Context, id string) (domain.Execution, error) {
	if r.parent.ID == id {
		return r.parent, nil
	}
	if r.pendingChild != nil && r.pendingChild.ID == id {
		return *r.pendingChild, nil
	}
	return domain.Execution{}, core.ErrNotFound
}

func (r *testExecRepo) FindPendingRetryChild(_ context.Context, parentID string) (domain.Execution, error) {
	if r.pendingChild != nil && r.pendingChild.RetryOfExecutionID != nil &&
		*r.pendingChild.RetryOfExecutionID == parentID && r.pendingChild.Status == domain.ExecutionStatusPending {
		return *r.pendingChild, nil
	}
	return domain.Execution{}, core.ErrNotFound
}

func (r *testExecRepo) MarkPendingTerminal(_ context.Context, id string, status domain.ExecutionStatus, reason domain.EndReason, _, _ time.Time) (int64, error) {
	r.skipped = append(r.skipped, skipCall{id: id, reason: reason})
	if r.parent.ID == id && r.parent.Status == domain.ExecutionStatusPending {
		r.parent.Status = status
		return 1, nil
	}
	if r.pendingChild != nil && r.pendingChild.ID == id && r.pendingChild.Status == domain.ExecutionStatusPending {
		r.pendingChild.Status = status
		return 1, nil
	}
	return 0, nil
}

// MarkExecutionTerminalIfActive mimics the SQL guard: only an active row
// transitions, and the win flips the in-memory status so a second call
// reports 0 rows.
func (r *testExecRepo) MarkExecutionTerminalIfActive(_ context.Context, id string, status domain.ExecutionStatus, _ *time.Time, _ *int, endReason *domain.EndReason, logPath *string, logSize *int64, _ domain.TerminalReport, _ time.Time) (int64, error) {
	r.terminalCalls++
	if r.beforeTerminal != nil {
		r.beforeTerminal()
	}
	if r.parent.ID != id || !r.parent.Status.IsActive() {
		return 0, nil
	}
	r.terminal = append(r.terminal, status)
	if endReason != nil {
		r.terminalReasons = append(r.terminalReasons, *endReason)
	}
	r.parent.Status = status
	if logPath != nil { // COALESCE: a NULL keeps a streamed run's chunk prefix
		r.parent.LogPath = logPath
	}
	r.parent.LogSize = logSize
	return 1, nil
}

func (r *testExecRepo) RewindQueuedByRunner(context.Context, string, time.Time) error { return nil }

// AttachExecutionLogArchive mimics the SQL: only a terminal row with no
// archive yet (NULL or a chunk prefix) accepts the late attach.
func (r *testExecRepo) AttachExecutionLogArchive(_ context.Context, id, logPath string, logSize int64, _ domain.TerminalReport, _ time.Time) (int64, error) {
	if r.parent.ID != id || !r.parent.Status.IsTerminal() || (r.parent.LogPath != nil && !strings.HasSuffix(*r.parent.LogPath, "/")) {
		return 0, nil
	}
	r.attached = append(r.attached, id)
	r.parent.LogPath = &logPath
	r.parent.LogSize = &logSize
	return 1, nil
}

func (r *testExecRepo) InsertExecutionEvent(_ context.Context, ev domain.ExecutionEvent) error {
	r.events = append(r.events, ev)
	return nil
}

func (r *testExecRepo) MarkExecutionAcked(_ context.Context, id, _ string, _, _ time.Time) (int64, error) {
	if r.parent.ID != id || r.parent.Status != domain.ExecutionStatusDispatched || r.parent.DaemonAckedAt != nil {
		return 0, nil
	}
	r.acked = append(r.acked, id)
	now := time.Now()
	r.parent.DaemonAckedAt = &now
	return 1, nil
}

func (r *testExecRepo) MarkExecutionRunning(_ context.Context, id, _ string, _, _, _ time.Time) (int64, error) {
	if r.parent.ID != id || r.parent.Status != domain.ExecutionStatusDispatched {
		return 0, nil
	}
	r.running = append(r.running, id)
	r.parent.Status = domain.ExecutionStatusRunning
	return 1, nil
}

func (r *testExecRepo) MarkExecutionStopping(_ context.Context, id string, _, _ time.Time) (int64, error) {
	if r.parent.ID != id ||
		(r.parent.Status != domain.ExecutionStatusDispatched && r.parent.Status != domain.ExecutionStatusRunning) {
		return 0, nil
	}
	r.stopping = append(r.stopping, id)
	r.parent.Status = domain.ExecutionStatusStopping
	return 1, nil
}

func (r *testExecRepo) InsertExecutionPending(_ context.Context, exec domain.Execution) (domain.Execution, error) {
	r.inserted = append(r.inserted, exec)
	return exec, nil
}

func (r *testExecRepo) hasEvent(kind domain.ExecutionEventKind) bool {
	for _, ev := range r.events {
		if ev.Kind == kind {
			return true
		}
	}
	return false
}

type testTaskRepo struct {
	task domain.Task
}

func (r *testTaskRepo) GetTaskByID(_ context.Context, id string) (domain.Task, error) {
	if r.task.ID == id {
		return r.task, nil
	}
	return domain.Task{}, core.ErrNotFound
}

type testTriggerRepo struct {
	rows []domain.TaskTrigger
}

func (r *testTriggerRepo) ListTaskTriggersBySource(_ context.Context, _ string) ([]domain.TaskTrigger, error) {
	return r.rows, nil
}

// slotsHeld returns a checker holding n slots of org1's runner and task.
func slotsHeld(runnerID, taskID string, n int) *memstate.ConcurrencyChecker {
	c := memstate.NewConcurrencyChecker(nil)
	for range n {
		_, _ = c.TryClaim(context.Background(), "org1", runnerID, taskID, 0, 0)
	}
	return c
}

// held returns the runner's live slot count in org1.
func held(c *memstate.ConcurrencyChecker, runnerID, taskID string) int {
	n, _ := c.Held("org1", runnerID, taskID)
	return n
}

func newWriter(f *customFactory, conc *memstate.ConcurrencyChecker, wake *memstate.WakeIndex) *Writer {
	return New(Deps{
		Repos:       f,
		Concurrency: conc,
		Wake:        wake,
		Clock:       timex.NewFakeAt(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)),
		Logger:      slog.Default(),
	})
}

// recPub records every publish (stop cmds, synthesized updates, alerts).
type recPub struct{ payloads []any }

func (p *recPub) Publish(_ context.Context, _ string, payload any) error {
	p.payloads = append(p.payloads, payload)
	return nil
}

// newStopWriter wires a Writer whose terminalizer records stop cmds and
// alerts, and whose publisher records synthesized updates.
func newStopWriter(exec *testExecRepo, tasks *multiTaskRepo, trs *testTriggerRepo, stops, alerts, updates *recPub) *Writer {
	clk := timex.NewFakeAt(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC))
	return New(Deps{
		Repos:        &customFactory{exec: exec, task: tasks, trigger: trs},
		Concurrency:  memstate.NewConcurrencyChecker(nil),
		Wake:         memstate.NewWakeIndex(),
		Terminalizer: terminalize.New(terminalize.Deps{Concurrency: memstate.NewConcurrencyChecker(nil), Notifier: alerts, Stops: stops, Clock: clk, Logger: slog.Default()}),
		Publisher:    updates,
		Clock:        clk,
		Logger:       slog.Default(),
	})
}

// recordingSub delivers through the real in-process bus and records every
// topic that reached the statewriter's handlers.
type recordingSub struct {
	bus    *eventbus.Bus
	mu     sync.Mutex
	topics []string
}

func (r *recordingSub) Subscribe(ctx context.Context, topic, queue string, h core.MessageHandler) error {
	return r.bus.Subscribe(ctx, topic, queue, func(m core.InboundMessage) {
		h(m)
		r.mu.Lock()
		r.topics = append(r.topics, m.Topic)
		r.mu.Unlock()
	})
}

func (r *recordingSub) seen() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.topics...)
}

// multiTaskRepo implements TaskRepo and triggers.TaskRepo.
type multiTaskRepo struct {
	tasks     map[string]domain.Task
	noRoutes  bool // HasEnabledNotificationRoutes answers false
	reads     int  // GetTaskByID calls
	failReads int  // the next failReads GetTaskByID calls return a DB error
}

func (r *multiTaskRepo) HasEnabledNotificationRoutes(context.Context) (bool, error) {
	return !r.noRoutes, nil
}

func (r *multiTaskRepo) HasEnabledRouteListingKind(context.Context, string) (bool, error) {
	return !r.noRoutes, nil
}

func (r *multiTaskRepo) GetRunnerByID(_ context.Context, id string) (domain.Runner, error) {
	return domain.Runner{ID: id, Enabled: true}, nil
}

func (r *multiTaskRepo) GetTaskByID(_ context.Context, id string) (domain.Task, error) {
	r.reads++
	if r.failReads > 0 {
		r.failReads--
		return domain.Task{}, errors.New("db unavailable")
	}
	t, ok := r.tasks[id]
	if !ok {
		return domain.Task{}, core.ErrNotFound
	}
	return t, nil
}

func (r *multiTaskRepo) GetTaskByRunnerName(_ context.Context, runnerID, name string) (domain.Task, error) {
	for _, t := range r.tasks {
		if t.RunnerID == runnerID && t.Name == name {
			return t, nil
		}
	}
	return domain.Task{}, core.ErrNotFound
}

// customFactory wires customizable repos.
type customFactory struct {
	exec    *testExecRepo
	task    *multiTaskRepo
	trigger triggers.TaskTriggerRepo
}

// fakeInserter wraps testExecRepo as the retention.Inserter shape.
// Retention itself is exercised in internal/services/scheduler/retention.
type fakeInserter struct{ repo *testExecRepo }

func (f *fakeInserter) Insert(_ context.Context, exec domain.Execution, _ domain.Task) (domain.Execution, error) {
	f.repo.inserted = append(f.repo.inserted, exec)
	return exec, nil
}

// InsertService records exec as the repo's dispatched parent unless one is
// already there, like the guarded INSERT.
func (f *fakeInserter) InsertService(_ context.Context, exec domain.Execution, _ domain.Task) (bool, error) {
	if f.repo.parent.ID != "" {
		return false, nil
	}
	exec.Status = domain.ExecutionStatusDispatched
	f.repo.parent = exec
	return true, nil
}

func (f *fakeInserter) InsertCapped(ctx context.Context, exec domain.Execution, task domain.Task) (domain.Execution, bool, error) {
	row, err := f.Insert(ctx, exec, task)
	return row, err == nil, err
}

func (f *customFactory) OpenWriter(context.Context, string) (OrgRepos, func(), error) {
	return OrgRepos{Executions: f.exec, Tasks: f.task, Triggers: f.trigger, Inserter: &fakeInserter{repo: f.exec}}, func() {}, nil
}

type recordingArchives struct{ deletes [][]string }

func (a *recordingArchives) Delete(_ context.Context, _ string, paths []string) error {
	a.deletes = append(a.deletes, paths)
	return nil
}
