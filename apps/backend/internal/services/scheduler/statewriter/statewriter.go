// Package statewriter is the SOLE consumer of events.execution.update that
// writes DB state transitions. Any other writer would race with retries
// and timeout reconciliation. The package owns:
//
//   - the subscriptions on events.execution.*.*.{update,diagnostic}
//   - per-event open of the org DB
//   - the ack / running / stopping lifecycle writes
//   - terminal-state apply (via terminalize), retry insert, trigger expand
//   - daemon diagnostic (`error` frame) handling, incl. fatal rejections
//   - wake bump so the worker can pick up the new pending rows
package statewriter

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/logobject"
	"github.com/runwisp/station-backend/internal/msg"
	"github.com/runwisp/station-backend/internal/platform/memstate"
	"github.com/runwisp/station-backend/internal/platform/metrics"
	"github.com/runwisp/station-backend/internal/platform/timex"
	"github.com/runwisp/station-backend/internal/platform/wire"
	"github.com/runwisp/station-backend/internal/services/scheduler/terminalize"
	"github.com/runwisp/station-backend/internal/services/scheduler/triggers"
)

// ExecutionRepo is the per-org execution surface needed at transition time.
// Embeds terminalize.ExecutionRepo (guarded terminal UPDATE + timeline).
type ExecutionRepo interface {
	terminalize.ExecutionRepo

	GetExecutionByID(ctx context.Context, id string) (domain.Execution, error)
	FindPendingRetryChild(ctx context.Context, parentID string) (domain.Execution, error)
	// runnerID ("" skips the check) scopes ack/running to the execution's
	// own runner: another runner's frame must not move it.
	MarkExecutionAcked(ctx context.Context, id, runnerID string, ackedAt, updatedAt time.Time) (int64, error)
	// MarkExecutionRunning reports whether the row moved, and whether that armed
	// its run.long_running alert.
	MarkExecutionRunning(ctx context.Context, id, runnerID string, startedAt, ackedAt, updatedAt time.Time) (won, alertArmed bool, err error)
	MarkExecutionStopping(ctx context.Context, id string, stopDeadline, updatedAt time.Time) (int64, error)
	MarkPendingTerminal(ctx context.Context, id string, status domain.ExecutionStatus, reason domain.EndReason, finishedAt, updatedAt time.Time) (int64, error)
	// CorrectLostExecution, AttachExecutionLogArchive and the terminal
	// write (terminalize) each insert the log index row of an archive they
	// attach, in the same statement.
	CorrectLostExecution(ctx context.Context, id string, status domain.ExecutionStatus, finishedAt *time.Time, exitCode *int, endReason *domain.EndReason, logPath *string, logSize *int64, report domain.TerminalReport, updatedAt time.Time) (int64, error)
	StopLostExecution(ctx context.Context, id string, updatedAt time.Time) (int64, error)
	AttachExecutionLogArchive(ctx context.Context, id, logPath string, logSize int64, report domain.TerminalReport, updatedAt time.Time) (int64, error)
}

// TaskRepo lets statewriter read retry config off the parent task, and
// whether any notification route would deliver what it raises.
type TaskRepo interface {
	triggers.TaskRepo
	terminalize.RouteChecker
	HasEnabledRouteListingKind(ctx context.Context, kind string) (bool, error)
	GetTaskByRunnerName(ctx context.Context, runnerID, name string) (domain.Task, error)
}

// RetentionInserter is retention.Inserter's surface. Statewriter takes one
// alongside the repos because retry-on-failure inserts, trigger fan-out
// chains and recorded service runs must apply retention to the new row.
type RetentionInserter interface {
	triggers.RetentionInserter
	InsertService(ctx context.Context, exec domain.Execution, task domain.Task) (bool, error)
}

// OrgRepos is the per-org bundle an update works on, all bound to one org DB
// handle so the caller closes once.
type OrgRepos struct {
	Executions ExecutionRepo
	Tasks      TaskRepo
	Triggers   triggers.TaskTriggerRepo
	Inserter   RetentionInserter
}

// RepoFactory opens an org's OrgRepos. The closer MUST be invoked, even on
// error.
type RepoFactory interface {
	OpenWriter(ctx context.Context, orgID string) (OrgRepos, func(), error)
}

// Writer wires the dependencies needed to handle one update event.
type Writer struct {
	archives     logobject.ArchiveDeleter
	repos        RepoFactory
	wake         *memstate.WakeIndex
	nudge        func()
	terminalizer *terminalize.Terminalizer
	publisher    core.EventPublisher
	onArchive    func(orgID, executionID string)
	clock        timex.Clock
	logger       *slog.Logger
	metrics      *metrics.Registry
}

// Deps groups Writer constructor arguments.
type Deps struct {
	Repos       RepoFactory
	Concurrency *memstate.ConcurrencyChecker
	Wake        *memstate.WakeIndex
	// Nudge (optional) interrupts the scheduler worker's idle sleep after the
	// terminal wake bump, so a freed concurrency slot dispatches queued
	// pendings immediately instead of on the next sleepIdle poll.
	Nudge        func()
	Terminalizer *terminalize.Terminalizer
	// Archives (optional) drops a streamed run's chunks once its archive
	// landed; nil leaves them behind.
	Archives logobject.ArchiveDeleter
	// Publisher (optional) carries the update telling SSE viewers a pending
	// row was stopped.
	Publisher core.EventPublisher
	// OnArchiveLanded (optional) is told when a run's archive was attached,
	// by its terminal frame, a lost-run correction or a late attach, once
	// its log index row is committed with it.
	OnArchiveLanded func(orgID, executionID string)
	Clock           timex.Clock
	Logger          *slog.Logger
	Metrics         *metrics.Registry
}

// New builds a Writer. The notification-raised publish (terminalize.Deps.Notifier)
// is configured on the shared Terminalizer, not here: every terminal path
// publishes through the same notification queue publisher.
func New(d Deps) *Writer {
	logger := cmp.Or(d.Logger, slog.Default())
	term := d.Terminalizer
	if term == nil {
		term = terminalize.New(terminalize.Deps{
			Concurrency: d.Concurrency,
			Clock:       d.Clock,
			Logger:      logger,
			Metrics:     d.Metrics,
		})
	}
	if d.Archives == nil {
		d.Archives = logobject.Archives{}
	}
	return &Writer{
		archives:     d.Archives,
		repos:        d.Repos,
		wake:         d.Wake,
		nudge:        d.Nudge,
		terminalizer: term,
		publisher:    d.Publisher,
		onArchive:    d.OnArchiveLanded,
		clock:        d.Clock,
		logger:       logger,
		metrics:      d.Metrics,
	}
}

// Subscribe registers the "scheduler"-group subscriptions on the two state
// topics: execution updates and daemon diagnostics. Each gets its own
// mailbox, and neither matches the live-log or log-response topics that share
// the events.execution prefix (see msg.TopicFilterEventsExecutionUpdate).
func (w *Writer) Subscribe(ctx context.Context, bus core.Subscriber) error {
	if err := bus.Subscribe(ctx, msg.TopicFilterEventsExecutionUpdate, "scheduler", wire.Handler(w.logger, "statewriter: drop malformed update", func(ev msg.ExecutionUpdateEvent) {
		if err := w.handleEvent(ctx, ev); err != nil {
			w.logger.Error("statewriter: handle", "executionId", ev.ExecutionID, "err", err)
		}
	})); err != nil {
		return err
	}
	return bus.Subscribe(ctx, msg.TopicFilterEventsExecutionDiagnostic, "scheduler", wire.Handler(w.logger, "statewriter: drop malformed diagnostic", func(ev msg.ExecutionDiagnosticEvent) {
		if err := w.handleDiagnostic(ctx, ev); err != nil {
			w.logger.Error("statewriter: diagnostic", "executionId", ev.ExecutionID, "err", err)
		}
	}))
}

// HandleReport applies one queued report from the cmd.execution.report.>
// consumer: a running, stopping or terminal update (see
// msg.TopicExecutionReport for who publishes which). It is the same apply the
// best-effort events.execution.*.update path runs (which leaves a service
// run's updates to this one, see handleEvent), and every one is a
// guarded UPDATE (running: status='dispatched'; stopping: pending, then
// dispatched/running; terminal: still active), so consuming both the (lossy,
// fast) event and this (queued) copy converges: whichever lands first writes,
// the other is a no-op.
//
// Returns nil to ACK (handled, or a no-op the redelivery can't improve:
// malformed payload, a row that already moved on); a non-nil error to NAK so
// the queue redelivers a transient DB failure (MaxDeliver caps the loop).
// Takes raw bytes rather than a queue message so the consumer (schedulerapp)
// owns the ack/nak.
func (w *Writer) HandleReport(ctx context.Context, data []byte) error {
	var ev msg.ExecutionUpdateEvent
	if err := wire.Decode(data, &ev); err != nil {
		// Poison payload: redelivery won't fix it. Drop (ack).
		w.logger.Warn("statewriter: drop malformed queued report", "err", err)
		return nil
	}
	// Acks never ride the queue (the ack deadline sweep covers a lost one),
	// and nothing else is a valid report: ack and drop it rather than run
	// state machinery off a payload no producer sends.
	status := domain.ExecutionStatus(ev.Status)
	if ev.DaemonAck || (status != domain.ExecutionStatusRunning && status != domain.ExecutionStatusStopping && !status.IsTerminal()) {
		w.logger.Warn("statewriter: drop unexpected queued report",
			"orgId", ev.OrgID, "executionId", ev.ExecutionID, "status", ev.Status, "daemonAck", ev.DaemonAck)
		return nil
	}
	return w.handle(ctx, ev)
}

// handleEvent applies a best-effort update, except a service run's: only its
// queued copy (HandleReport) applies. A service run is recorded from its
// first update (InsertServiceExecution), so applied from both copies that
// update would race itself and leave a gap in the run numbers, and this
// path, which may overtake, would number a later run before an earlier one.
func (w *Writer) handleEvent(ctx context.Context, ev msg.ExecutionUpdateEvent) error {
	if ev.Service != nil {
		return nil
	}
	return w.handle(ctx, ev)
}

func (w *Writer) handle(ctx context.Context, ev msg.ExecutionUpdateEvent) error {
	if ev.OrgID == "" || ev.ExecutionID == "" {
		return fmt.Errorf("statewriter: missing org or execution id")
	}
	if ev.Reconciled {
		// Synthesized by a scheduler-side reconciler after it already
		// committed the transition: consuming it again would just lose the
		// guarded-UPDATE race. It exists for SSE viewers only.
		return nil
	}

	now := w.clock.Now()
	if ev.Service != nil && !ev.DaemonAck {
		if err := w.recordServiceRun(ctx, ev, now); err != nil {
			return err
		}
	}
	status := domain.ExecutionStatus(ev.Status)
	switch {
	case ev.DaemonAck:
		return w.applyAck(ctx, ev, now)
	case status == domain.ExecutionStatusRunning:
		return w.applyRunning(ctx, ev, now)
	case status == domain.ExecutionStatusStopping:
		return w.applyStopping(ctx, ev, now)
	case status.IsTerminal():
		return w.applyTerminal(ctx, ev, now)
	default:
		w.logger.Warn("statewriter: drop update with unknown status",
			"orgId", ev.OrgID, "executionId", ev.ExecutionID, "status", ev.Status)
		return nil
	}
}

// withExecRepo opens the per-org execution repo, runs fn against it, and
// closes it: the open / err-wrap / defer-close idiom every single-repo apply
// path shares. Terminal paths use finishTerminal instead.
func (w *Writer) withExecRepo(ctx context.Context, orgID string, fn func(ExecutionRepo) error) error {
	r, closeFn, err := w.repos.OpenWriter(ctx, orgID)
	defer closeFn()
	if err != nil {
		return fmt.Errorf("open org db: %w", err)
	}
	return fn(r.Executions)
}

// applyAck records the daemon's ok dispatch result: clears the ack deadline so
// the sweep stops counting down. The expected_terminal_by reaper remains the
// backstop for an acked execution that never starts.
func (w *Writer) applyAck(ctx context.Context, ev msg.ExecutionUpdateEvent, now time.Time) error {
	return w.withExecRepo(ctx, ev.OrgID, func(execs ExecutionRepo) error {
		rows, err := execs.MarkExecutionAcked(ctx, ev.ExecutionID, ev.RunnerID, now, now)
		if err != nil {
			return fmt.Errorf("mark acked: %w", err)
		}
		if rows == 0 {
			// Late or duplicate ack: the row already started or terminalized
			// (or another runner's frame named it).
			w.logger.Debug("statewriter: ack ignored (row moved on)",
				"orgId", ev.OrgID, "executionId", ev.ExecutionID)
			return nil
		}
		// No daemon-acked timeline write: the API synthesizes it from
		// daemon_acked_at (dispatchmgmt.withRowEvents).
		return nil
	})
}

// applyRunning flips dispatched → running. When the running update lands
// before the dispatch's ok result this doubles as the implicit ack.
func (w *Writer) applyRunning(ctx context.Context, ev msg.ExecutionUpdateEvent, now time.Time) error {
	r, closeFn, err := w.repos.OpenWriter(ctx, ev.OrgID)
	defer closeFn()
	if err != nil {
		return fmt.Errorf("open org db: %w", err)
	}
	execs, tasks := r.Executions, r.Tasks
	startedAt := now
	if ev.StartedAt != nil {
		startedAt = *ev.StartedAt
	}
	won, alertArmed, err := execs.MarkExecutionRunning(ctx, ev.ExecutionID, ev.RunnerID, startedAt, now, now)
	if err != nil {
		return fmt.Errorf("mark running: %w", err)
	}
	if !won {
		// Already running (reconnect snapshot), stopping, or terminal. The
		// terminal sub-case can be a zombie: the scheduler gave the run up for
		// dead on a disconnect and spawned a retry, but the daemon is evidently
		// still alive and running it. Cancel the pending retry so the task
		// never runs twice. Best-effort: a failure here just leaves the
		// (rare) double-run possibility the timeout reaper later cleans up.
		if err := w.zombieCancelIfResurrected(ctx, execs, ev.OrgID, ev.ExecutionID, ev.RunnerID, ev.ConnectionID, now); err != nil {
			w.logger.Warn("statewriter: zombie-cancel check",
				"orgId", ev.OrgID, "executionId", ev.ExecutionID, "err", err)
		}
		w.logger.Debug("statewriter: running update ignored (row not dispatched)",
			"orgId", ev.OrgID, "executionId", ev.ExecutionID)
		return nil
	}
	if alertArmed {
		// Now, not at the alert: a bump past the worker's lease is lost when a
		// cycle is just parking the org, and the next cycle finds the deadline.
		w.wake.Bump(ev.OrgID, now.UnixMilli())
	}
	// No running timeline write: the API synthesizes it from started_at
	// (dispatchmgmt.withRowEvents).
	w.raiseStarted(ctx, execs, tasks, ev.OrgID, ev.ExecutionID, startedAt)
	return nil
}

// raiseStarted raises the opt-in run.started notification for the execution
// that just won the dispatched -> running transition (the guarded UPDATE makes
// it exactly-once per run). Best-effort: a failed lookup or publish drops only
// the notification. run.started is opt-in (only a route listing it matches),
// so an org without such a route pays one EXISTS read per start instead of the
// execution + task reads and the notification queue publish. A failed lookup raises
// anyway: a spurious publish is dropped by the consumer, a skipped one is lost.
func (w *Writer) raiseStarted(ctx context.Context, execs ExecutionRepo, tasks TaskRepo, orgID, executionID string, startedAt time.Time) {
	routed, err := tasks.HasEnabledRouteListingKind(ctx, string(domain.KindRunStarted))
	if err != nil {
		w.logger.Warn("statewriter: run.started route lookup", "orgId", orgID, "err", err)
	} else if !routed {
		return
	}
	exec, err := execs.GetExecutionByID(ctx, executionID)
	if err != nil {
		w.logger.Warn("statewriter: run.started execution lookup", "executionId", executionID, "err", err)
		return
	}
	task, err := tasks.GetTaskByID(ctx, exec.TaskID)
	if err != nil && !errors.Is(err, core.ErrNotFound) {
		w.logger.Warn("statewriter: run.started task lookup", "executionId", executionID, "err", err)
		return
	}
	w.terminalizer.Raise(ctx, msg.NotificationRaisedEvent{
		OrgID:       orgID,
		TaskID:      exec.TaskID,
		TaskName:    task.Name,
		ExecutionID: executionID,
		RunnerID:    exec.RunnerID,
		Kind:        string(domain.KindRunStarted),
		OccurredAt:  startedAt.UnixMilli(),
	})
}

// applyStopping handles the API's stop intent; the scheduler, not the API,
// decides what a stop means for the row as it stands:
//
//   - pending: no runner has it, so end it here as stopped/manual-stop. The
//     UPDATE is guarded on pending, as is the worker's MarkExecutionDispatched,
//     so exactly one of the two wins. A user's stop is not a failure: no
//     retry or alert runs, only "finishes any way" triggers, and no daemon
//     round trip is needed (it would answer not_found and end the row
//     err/rejected).
//   - dispatched/running: terminalize.RequestStop moves it to stopping and,
//     only on winning, sends the runner the stop; the wake bump at the
//     deadline lets the sweep end it stopped/abandoned if the runner never
//     reports a terminal state.
//   - crashed/connection-lost: its runner may still be running it; see stopLost.
//   - anything else (already stopping, terminal): a duplicate; nothing to do.
func (w *Writer) applyStopping(ctx context.Context, ev msg.ExecutionUpdateEvent, now time.Time) error {
	r, closeFn, err := w.repos.OpenWriter(ctx, ev.OrgID)
	defer closeFn()
	if err != nil {
		return fmt.Errorf("open org db: %w", err)
	}
	execs, tasks := r.Executions, r.Tasks

	reason := cmp.Or(ev.EndReason, string(domain.EndReasonManualStop))
	rows, err := execs.MarkPendingTerminal(ctx, ev.ExecutionID, domain.ExecutionStatusStopped, domain.EndReasonManualStop, now, now)
	if err != nil {
		return fmt.Errorf("stop pending: %w", err)
	}
	if rows == 1 {
		w.stoppedPending(ctx, r, ev.OrgID, ev.ExecutionID, reason, now)
		return nil
	}
	exec, err := execs.GetExecutionByID(ctx, ev.ExecutionID)
	if err != nil {
		if errors.Is(err, core.ErrNotFound) {
			return nil
		}
		return fmt.Errorf("load row: %w", err)
	}
	if lostToDisconnect(exec, exec.RunnerID) {
		return w.stopLost(ctx, execs, ev.OrgID, exec, now)
	}
	if !exec.Status.IsActive() || exec.Status == domain.ExecutionStatusStopping {
		return nil // a duplicate: the row already moved on
	}
	// The task's gracefulStop sizes the stop deadline. A deleted task falls
	// back to the daemon default; any other read error is retried (the row
	// is still unchanged, so the redelivery decides afresh).
	task, err := tasks.GetTaskByID(ctx, exec.TaskID)
	if err != nil && !errors.Is(err, core.ErrNotFound) {
		return fmt.Errorf("get task: %w", err)
	}
	deadline, won, err := w.terminalizer.RequestStop(ctx, execs, ev.OrgID, exec, task.GracefulStop, reason)
	if err != nil {
		return fmt.Errorf("mark stopping: %w", err)
	}
	if !won {
		w.logger.Debug("statewriter: stopping ignored (row not dispatched/running)",
			"orgId", ev.OrgID, "executionId", ev.ExecutionID, "status", exec.Status)
		return nil
	}
	w.wake.Bump(ev.OrgID, deadline.UnixMilli())
	return nil
}

// stoppedPending records the terminal a stopped pending row just took and
// tells SSE viewers, then starts what follows the run however it ends. The row
// held no slot, and a user's stop runs no retry or alert.
func (w *Writer) stoppedPending(ctx context.Context, r OrgRepos, orgID, executionID, reason string, now time.Time) {
	defer w.expandStopped(ctx, r, orgID, executionID, now)
	terminalize.RecordEvent(ctx, w.logger, r.Executions, executionID, now, domain.ExecutionEventTerminal,
		domain.EventDetail("status", string(domain.ExecutionStatusStopped),
			"endReason", string(domain.EndReasonManualStop), "reason", reason))
	if w.metrics != nil {
		w.metrics.ExecutionsTerminal.WithLabelValues(string(domain.EndReasonManualStop)).Inc()
	}
	if w.publisher == nil {
		return
	}
	ev := msg.ExecutionUpdateEvent{
		OrgID:       orgID,
		ExecutionID: executionID,
		Status:      string(domain.ExecutionStatusStopped),
		EndReason:   string(domain.EndReasonManualStop),
		FinishedAt:  &now,
		Reconciled:  true,
	}
	if err := w.publisher.Publish(ctx, msg.TopicExecutionUpdate(orgID, executionID), ev); err != nil {
		w.logger.Warn("statewriter: publish stopped update", "orgId", orgID, "executionId", executionID, "err", err)
	}
}

// expandStopped fires the triggers of a run stopped before it started.
func (w *Writer) expandStopped(ctx context.Context, r OrgRepos, orgID, executionID string, now time.Time) {
	exec, err := r.Executions.GetExecutionByID(ctx, executionID)
	if err != nil {
		w.logger.Warn("statewriter: triggers of a stopped run", "orgId", orgID, "executionId", executionID, "err", err)
		return
	}
	terminalize.ExpandTriggers(ctx, terminalize.PostEffectsDeps{
		Tasks: r.Tasks, Triggers: r.Triggers, Execs: r.Executions, Inserter: r.Inserter,
	}, w.clock, w.logger, orgID, exec)
	w.wake.Bump(orgID, now.UnixMilli())
	if w.nudge != nil {
		w.nudge()
	}
}

// runnerMatches reports whether a frame from runnerID may move exec. An empty
// runnerID (a frame not from a runner connection) is unchecked.
func runnerMatches(exec domain.Execution, runnerID string) bool {
	return runnerID == "" || exec.RunnerID == runnerID
}

func timeOrNil(t *time.Time) *time.Time {
	if t == nil {
		return nil
	}
	v := *t
	return &v
}
