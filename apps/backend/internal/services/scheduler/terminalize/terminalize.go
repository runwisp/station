// Package terminalize is the single exactly-once terminal-transition path.
// Every writer that flips an execution to a terminal state (statewriter on
// daemon updates, the timeout reaper, the ack-timeout sweep, the disconnect
// consumer, the dispatch reaper, fatal diagnostics) routes through Apply so
// the guarded UPDATE's rows-affected result gates every side effect: slot
// release, timeline event, metric, and the synthesized update publish.
// Concurrent terminal writers race on the UPDATE; exactly one wins.
package terminalize

import (
	"context"
	"log/slog"
	"time"

	"github.com/oklog/ulid/v2"

	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/logobject"
	"github.com/runwisp/station-backend/internal/msg"
	"github.com/runwisp/station-backend/internal/platform/memstate"
	"github.com/runwisp/station-backend/internal/platform/metrics"
	"github.com/runwisp/station-backend/internal/platform/timex"
)

// EventRepo is the timeline-append surface. Split out so non-terminal
// writers (dispatch deferrals, statewriter acks, ...) can share RecordEvent
// without needing the terminal UPDATE.
type EventRepo interface {
	InsertExecutionEvent(ctx context.Context, ev domain.ExecutionEvent) error
}

// ExecutionRepo is the per-org surface Apply writes through. Implemented by
// orgrepo.Repo; supplied per call because the org DB handle is owned by the
// caller's open/close cycle.
type ExecutionRepo interface {
	EventRepo
	MarkExecutionTerminalIfActive(ctx context.Context, id string, status domain.ExecutionStatus, finishedAt *time.Time, exitCode *int, endReason *domain.EndReason, logPath *string, logSize *int64, report domain.TerminalReport, updatedAt time.Time) (int64, error)
	// RewindQueuedByRunner makes the runner's slot-waiting pending rows due
	// now; Apply calls it after releasing a slot.
	RewindQueuedByRunner(ctx context.Context, runnerID string, now time.Time) error
}

// Terminal describes one terminal transition.
type Terminal struct {
	Status     domain.ExecutionStatus
	FinishedAt *time.Time // nil → clock.Now()
	ExitCode   *int
	EndReason  domain.EndReason // "" → no end reason recorded
	LogPath    string
	LogSize    int64
	// LogChunks is the streamed chunk count the runner reported (nil:
	// unknown). Only the statewriter reads it, to drop the chunks once
	// LogPath replaced them.
	LogChunks *int
	Report    domain.TerminalReport
	// EventKind overrides the timeline entry kind; zero value falls back to
	// ExecutionEventTerminal. EventDetail rides alongside the standard
	// status/endReason detail when set.
	EventKind   domain.ExecutionEventKind
	EventDetail string
	// Publish, when true, emits a synthesized ExecutionUpdateEvent (with
	// Reconciled=true) after winning the race so SSE viewers converge.
	// Writers reacting to an update event already on the bus leave it false;
	// reconcilers that originate the transition set it.
	Publish bool
}

// Terminalizer bundles the cross-cutting deps shared by all terminal paths.
type Terminalizer struct {
	concurrency *memstate.ConcurrencyChecker
	publisher   core.EventPublisher
	notifier    core.EventPublisher
	stops       core.QueuePublisher
	clock       timex.Clock
	logger      *slog.Logger
	metrics     *metrics.Registry
}

// Deps groups constructor arguments.
type Deps struct {
	Concurrency *memstate.ConcurrencyChecker
	Publisher   core.EventPublisher
	// Notifier publishes RunPostEffects' notification-raised event. It must be
	// the work-queue publisher (targets the notification queue) so a
	// momentarily busy or failing delivery consumer never drops the alert. Defaults to
	// Publisher (best-effort) when unset: production always sets this
	// explicitly; the fallback only matters for tests/callers that never
	// exercise the notification path.
	Notifier core.EventPublisher
	// Stops is the work-queue publisher RequestStop sends cmd.execution.stop
	// through (consumed by the hub's stop consumer). Nil logs instead: the
	// stop deadline still ends the row.
	Stops   core.QueuePublisher
	Clock   timex.Clock
	Logger  *slog.Logger
	Metrics *metrics.Registry
}

// New builds a Terminalizer.
func New(d Deps) *Terminalizer {
	logger := d.Logger
	if logger == nil {
		logger = slog.Default()
	}
	clock := d.Clock
	if clock == nil {
		clock = timex.System()
	}
	notifier := d.Notifier
	if notifier == nil {
		notifier = d.Publisher
	}
	return &Terminalizer{
		concurrency: d.Concurrency,
		publisher:   d.Publisher,
		notifier:    notifier,
		stops:       d.Stops,
		clock:       clock,
		logger:      logger,
		metrics:     d.Metrics,
	}
}

// Apply runs the guarded terminal UPDATE and, only on winning (rows==1),
// the side effects. exec must be the row as loaded before the UPDATE: its
// Status decides whether a concurrency slot is held and must be released.
// Returns whether this caller won the transition; callers gate their own
// follow-ups (retry insert, trigger fan-out, wake bump) on it.
func (t *Terminalizer) Apply(ctx context.Context, repo ExecutionRepo, orgID string, exec domain.Execution, term Terminal) (bool, error) {
	// The storage key is untrusted input on the daemon path. Holding it to the
	// execution's own namespace keeps a later download or retention delete from
	// naming another organization's object; the state still lands without it.
	if term.LogPath != "" && !logobject.OwnsExecutionKey(orgID, exec.ID, term.LogPath) {
		t.logger.Warn("terminalize: dropping log path outside the execution's object key",
			"orgId", orgID, "executionId", exec.ID)
		term.LogPath = ""
		term.LogSize = 0
	}

	now := t.clock.Now()
	finished := term.FinishedAt
	if finished == nil {
		finished = &now
	}
	var endReason *domain.EndReason
	if term.EndReason != "" {
		v := term.EndReason
		endReason = &v
	}
	var logPath *string
	if term.LogPath != "" {
		logPath = &term.LogPath
	}
	var logSize *int64
	if term.LogSize > 0 {
		v := term.LogSize
		logSize = &v
	}

	rows, err := repo.MarkExecutionTerminalIfActive(ctx, exec.ID,
		term.Status, finished, term.ExitCode, endReason, logPath, logSize, term.Report, now)
	if err != nil {
		return false, err
	}
	if rows == 0 {
		// Someone else terminalized (or the row never existed). Their win
		// already ran the side effects: ours must not.
		t.logger.Debug("terminalize: lost terminal race",
			"orgId", orgID, "executionId", exec.ID, "status", term.Status)
		return false, nil
	}

	t.recordEvent(ctx, repo, exec.ID, *finished, term)

	// A service run never claimed a slot (its daemon started it, not the
	// dispatcher; ActiveConcurrencyByRunner skips it too), so releasing one
	// here would free a task run's slot and let the runner exceed its limit.
	if exec.Status.HoldsConcurrencySlot() && exec.TriggeredBy != domain.TriggerCodeService {
		if err := t.concurrency.Release(ctx, orgID, exec.RunnerID, exec.TaskID); err != nil {
			t.logger.Warn("terminalize: concurrency release",
				"orgId", orgID, "executionId", exec.ID, "err", err)
		}
		// Queued siblings sit out dispatch.QueueFallback; make them due now so
		// the caller's wake (statewriter/disconnect bump, or the worker's own
		// next-wake from MIN(dispatch_after)) hands them the freed slot.
		// Best-effort: on failure they still dispatch when the fallback lapses.
		if err := repo.RewindQueuedByRunner(ctx, exec.RunnerID, now); err != nil {
			t.logger.Warn("terminalize: rewind queued",
				"orgId", orgID, "executionId", exec.ID, "err", err)
		}
	}

	if t.metrics != nil {
		reason := "unknown"
		if term.EndReason != "" {
			reason = string(term.EndReason)
		}
		t.metrics.ExecutionsTerminal.WithLabelValues(reason).Inc()
	}

	if term.Publish && t.publisher != nil {
		ev := msg.ExecutionUpdateEvent{
			OrgID:       orgID,
			ExecutionID: exec.ID,
			Status:      string(term.Status),
			ExitCode:    term.ExitCode,
			FinishedAt:  finished,
			EndReason:   string(term.EndReason),
			Reconciled:  true,
		}
		if err := t.publisher.Publish(ctx, msg.TopicExecutionUpdate(orgID, exec.ID), ev); err != nil {
			t.logger.Warn("terminalize: publish synthesized update",
				"orgId", orgID, "executionId", exec.ID, "err", err)
		}
	}
	return true, nil
}

// recordEvent appends the timeline entry. Best-effort: a missing timeline
// row must never fail (or roll back) the committed transition.
func (t *Terminalizer) recordEvent(ctx context.Context, repo EventRepo, executionID string, ts time.Time, term Terminal) {
	kind := term.EventKind
	if kind == "" {
		kind = domain.ExecutionEventTerminal
	}
	RecordEvent(ctx, t.logger, repo, executionID, ts, kind,
		domain.EventDetail("status", string(term.Status), "endReason", string(term.EndReason), "detail", term.EventDetail))
}

// RecordEvent appends one timeline entry, WARN-logging failures instead of
// returning them: a missing timeline row must never fail a state
// transition. Shared by every timeline writer in the scheduler.
func RecordEvent(ctx context.Context, logger *slog.Logger, repo EventRepo, executionID string, ts time.Time, kind domain.ExecutionEventKind, detail string) {
	if logger == nil {
		logger = slog.Default()
	}
	if err := repo.InsertExecutionEvent(ctx, domain.ExecutionEvent{
		ID:          ulid.Make().String(),
		ExecutionID: executionID,
		TS:          ts,
		Kind:        kind,
		Detail:      detail,
	}); err != nil {
		logger.Warn("timeline: event insert",
			"executionId", executionID, "kind", kind, "err", err)
	}
}
