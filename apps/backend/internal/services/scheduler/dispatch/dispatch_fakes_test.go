package dispatch

import (
	"cmp"
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/msg"
	"github.com/runwisp/station-backend/internal/platform/memstate"
	"github.com/runwisp/station-backend/internal/platform/timex"
)

// liveRegistry returns a registry with conns live; a conn without an org or
// runner is org1's r1.
func liveRegistry(conns ...domain.RunnerConnection) *memstate.ConnectionRegistry {
	reg := memstate.NewConnectionRegistry(memstate.ConnRegistryDeps{})
	for _, c := range conns {
		c.OrgID = cmp.Or(c.OrgID, "org1")
		c.RunnerID = cmp.Or(c.RunnerID, "r1")
		_ = reg.Register(context.Background(), c)
	}
	return reg
}

// one and two are concurrency limits for task literals.
var one, two = 1, 2

// atLimit returns a checker on which org1's task t1 (declared with
// ConcurrencyLimit: &one) of runner r1 already holds its one slot.
func atLimit() *memstate.ConcurrencyChecker {
	c := memstate.NewConcurrencyChecker(nil)
	_, _ = c.TryClaim(context.Background(), "org1", "r1", "t1", 0, 0)
	return c
}

// held returns the slots org1's runner r1 holds.
func held(c *memstate.ConcurrencyChecker) int {
	n, _ := c.Held("org1", "r1", "t1")
	return n
}

type fakePublisher struct {
	// raised captures notification-raised events (the default Terminalizer
	// falls back to this publisher as its notifier).
	raised []msg.NotificationRaisedEvent
}

func (f *fakePublisher) Publish(_ context.Context, _ string, payload any) error {
	if e, ok := payload.(msg.NotificationRaisedEvent); ok {
		f.raised = append(f.raised, e)
	}
	return nil
}

type fakeRepo struct {
	dispatched         []string
	dispatchedTo       map[string]string // executionID → connectionID
	dispatchedLogPath  map[string]string // executionID → log_path set at dispatch
	dispatchedDeadline *time.Time
	ackDeadline        *time.Time
	dispatchNoRows     bool // MarkExecutionDispatched reports 0 rows
	redispatched       []string
	redispatchNoRows   bool // MarkExecutionRedispatched reports 0 rows
	terminal           []string
	terminalReason     map[string]domain.EndReason
	terminalNoRows     bool // MarkExecutionTerminalIfActive reports 0 rows
	events             []domain.ExecutionEvent
	skipped            []string
	incremented        int
	deferredQueue      int
	queuedAt           *time.Time
	lastDispatchAfter  time.Time
	inserted           []domain.Execution
	insertErr          error
	insertCounter      int
	// terminateCandidate (optional) is the active sibling
	// TerminateCandidateByRunnerTask returns; stopping records the
	// MarkExecutionStopping wins with their deadlines.
	terminateCandidate *domain.Execution
	stopping           []string
	stopDeadline       time.Time
}

func (f *fakeRepo) MarkExecutionDispatched(_ context.Context, id, connID string, _ *string, expectedTerminalBy *time.Time, ackDeadline time.Time, logPath *string, _ time.Time) (int64, error) {
	if f.dispatchNoRows {
		return 0, nil
	}
	f.dispatched = append(f.dispatched, id)
	if logPath != nil {
		if f.dispatchedLogPath == nil {
			f.dispatchedLogPath = map[string]string{}
		}
		f.dispatchedLogPath[id] = *logPath
	}
	if f.dispatchedTo == nil {
		f.dispatchedTo = map[string]string{}
	}
	f.dispatchedTo[id] = connID
	if expectedTerminalBy != nil {
		t := *expectedTerminalBy
		f.dispatchedDeadline = &t
	}
	f.ackDeadline = &ackDeadline
	return 1, nil
}

func (f *fakeRepo) MarkExecutionRedispatched(_ context.Context, id, connID string, _ *string, ackDeadline time.Time, _ time.Time) (int64, error) {
	if f.redispatchNoRows {
		return 0, nil
	}
	f.redispatched = append(f.redispatched, id)
	if f.dispatchedTo == nil {
		f.dispatchedTo = map[string]string{}
	}
	f.dispatchedTo[id] = connID
	f.ackDeadline = &ackDeadline
	return 1, nil
}

func (f *fakeRepo) MarkExecutionTerminalIfActive(_ context.Context, id string, _ domain.ExecutionStatus, _ *time.Time, _ *int, reason *domain.EndReason, _ *string, _ *int64, _ domain.TerminalReport, _ time.Time) (int64, error) {
	if f.terminalNoRows {
		return 0, nil
	}
	f.terminal = append(f.terminal, id)
	if reason != nil {
		if f.terminalReason == nil {
			f.terminalReason = map[string]domain.EndReason{}
		}
		f.terminalReason[id] = *reason
	}
	return 1, nil
}

func (f *fakeRepo) InsertExecutionEvent(_ context.Context, ev domain.ExecutionEvent) error {
	f.events = append(f.events, ev)
	return nil
}

// GetExecutionByID backs triggers.ExecutionRepo (chain-depth walk). No test
// execution sets TriggeredByExecutionID, so the walk never calls this; it
// exists only to satisfy the widened ExecutionRepo interface.
func (f *fakeRepo) GetExecutionByID(_ context.Context, _ string) (domain.Execution, error) {
	return domain.Execution{}, core.ErrNotFound
}

// GetTaskByID and ListTaskTriggersBySource back triggers.TaskRepo /
// triggers.TaskTriggerRepo for the reap tests that exercise
// terminalize.RunPostEffects; other tests never reach that path.
func (f *fakeRepo) GetRunnerByID(_ context.Context, id string) (domain.Runner, error) {
	return domain.Runner{ID: id, Enabled: true}, nil
}

func (f *fakeRepo) GetTaskByID(_ context.Context, id string) (domain.Task, error) {
	return domain.Task{ID: id, Enabled: true}, nil
}

func (f *fakeRepo) ListTaskTriggersBySource(_ context.Context, _ string) ([]domain.TaskTrigger, error) {
	return nil, nil
}

func (f *fakeRepo) InsertExecutionPending(_ context.Context, exec domain.Execution) (domain.Execution, error) {
	if f.insertErr != nil {
		return domain.Execution{}, f.insertErr
	}
	f.insertCounter++
	if exec.ID == "" {
		exec.ID = fmt.Sprintf("ins-%d", f.insertCounter)
	}
	f.inserted = append(f.inserted, exec)
	return exec, nil
}

func (f *fakeRepo) MarkPendingTerminal(_ context.Context, id string, _ domain.ExecutionStatus, _ domain.EndReason, _, _ time.Time) (int64, error) {
	f.skipped = append(f.skipped, id)
	return 1, nil
}

func (f *fakeRepo) IncrementDispatchAttempts(_ context.Context, _ string, dispatchAfter, _ time.Time) error {
	f.incremented++
	f.lastDispatchAfter = dispatchAfter
	return nil
}

// DeferQueuePending mimics queued_at = COALESCE(queued_at, now).
func (f *fakeRepo) DeferQueuePending(_ context.Context, _ string, dispatchAfter, now time.Time) error {
	f.deferredQueue++
	f.lastDispatchAfter = dispatchAfter
	if f.queuedAt == nil {
		f.queuedAt = &now
	}
	return nil
}

func (f *fakeRepo) RewindQueuedByRunner(context.Context, string, time.Time) error { return nil }

func (f *fakeRepo) TerminateCandidateByRunnerTask(context.Context, string, string) (domain.Execution, error) {
	if f.terminateCandidate == nil {
		return domain.Execution{}, core.ErrNotFound
	}
	return *f.terminateCandidate, nil
}

// MarkExecutionStopping mimics the dispatched/running guard.
func (f *fakeRepo) MarkExecutionStopping(_ context.Context, id string, deadline, _ time.Time) (int64, error) {
	c := f.terminateCandidate
	if c == nil || c.ID != id || (c.Status != domain.ExecutionStatusDispatched && c.Status != domain.ExecutionStatusRunning) {
		return 0, nil
	}
	c.Status = domain.ExecutionStatusStopping
	f.stopping = append(f.stopping, id)
	f.stopDeadline = deadline
	return 1, nil
}

// fakeInserter wraps fakeRepo so dispatch's fan-out path goes through the
// retention.Inserter shape. The tests only assert on the underlying repo
// writes; retention itself is exercised in
// internal/services/scheduler/retention.
type fakeInserter struct{ repo *fakeRepo }

func (f fakeInserter) Insert(ctx context.Context, exec domain.Execution, _ domain.Task) (domain.Execution, error) {
	return f.repo.InsertExecutionPending(ctx, exec)
}

func (f fakeInserter) InsertCapped(ctx context.Context, exec domain.Execution, task domain.Task) (domain.Execution, bool, error) {
	row, err := f.Insert(ctx, exec, task)
	return row, err == nil, err
}

type capturedDispatch struct {
	cmd msg.ExecutionDispatchCmd
}

type fakeDispatchPublisher struct {
	calls []capturedDispatch
	err   error
}

func (f *fakeDispatchPublisher) PublishDispatchCmd(_ context.Context, cmd msg.ExecutionDispatchCmd) error {
	f.calls = append(f.calls, capturedDispatch{cmd: cmd})
	return f.err
}

func newDispatcher(reg *memstate.ConnectionRegistry, conc *memstate.ConcurrencyChecker, pub *fakePublisher, clk timex.Clock) *Dispatcher {
	return New(Deps{
		Registry:    reg,
		Concurrency: conc,
		Publisher:   pub,
		Clock:       clk,
		Logger:      slog.Default(),
	})
}

func newDispatcherWithQueue(reg *memstate.ConnectionRegistry, conc *memstate.ConcurrencyChecker, pub *fakePublisher, dp *fakeDispatchPublisher, clk timex.Clock) *Dispatcher {
	return New(Deps{
		Registry:          reg,
		Concurrency:       conc,
		Publisher:         pub,
		DispatchPublisher: dp,
		Clock:             clk,
		Logger:            slog.Default(),
	})
}

type stopCapture struct{ cmds []msg.ExecutionStopCmd }

func (c *stopCapture) Publish(_ context.Context, _ string, payload any) error {
	if cmd, ok := payload.(msg.ExecutionStopCmd); ok {
		c.cmds = append(c.cmds, cmd)
	}
	return nil
}
