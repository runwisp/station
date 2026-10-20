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
	InsertExecutionPending(ctx context.Context, exec domain.Execution) (domain.Execution, error)
	// runnerID ("" skips the check) scopes ack/running to the execution's
	// own runner: another runner's frame must not move it.
	MarkExecutionAcked(ctx context.Context, id, runnerID string, ackedAt, updatedAt time.Time) (int64, error)
	MarkExecutionRunning(ctx context.Context, id, runnerID string, startedAt, ackedAt, updatedAt time.Time) (int64, error)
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
	concurrency  *memstate.ConcurrencyChecker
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
	logger := d.Logger
	if logger == nil {
		logger = slog.Default()
	}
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
		concurrency:  d.Concurrency,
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
	if err := bus.Subscribe(ctx, msg.TopicFilterEventsExecutionUpdate, "scheduler", func(m core.InboundMessage) {
		var ev msg.ExecutionUpdateEvent
		if err := wire.Decode(m.Data, &ev); err != nil {
			w.logger.Warn("statewriter: drop malformed update", "topic", m.Topic, "err", err)
			return
		}
		if err := w.handle(ctx, ev); err != nil {
			w.logger.Error("statewriter: handle", "executionId", ev.ExecutionID, "err", err)
		}
	}); err != nil {
		return err
	}
	return bus.Subscribe(ctx, msg.TopicFilterEventsExecutionDiagnostic, "scheduler", func(m core.InboundMessage) {
		var ev msg.ExecutionDiagnosticEvent
		if err := wire.Decode(m.Data, &ev); err != nil {
			w.logger.Warn("statewriter: drop malformed diagnostic", "topic", m.Topic, "err", err)
			return
		}
		if err := w.handleDiagnostic(ctx, ev); err != nil {
			w.logger.Error("statewriter: diagnostic", "executionId", ev.ExecutionID, "err", err)
		}
	})
}

