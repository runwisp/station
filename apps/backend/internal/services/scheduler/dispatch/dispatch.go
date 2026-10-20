// Package dispatch is the per-execution decision: is the runner reachable,
// does the org have a free concurrency slot, and otherwise what to do.
package dispatch

import (
	"cmp"
	"context"
	"fmt"
	"hash/fnv"
	"log/slog"
	"slices"
	"time"

	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/logobject"
	"github.com/runwisp/station-backend/internal/msg"
	"github.com/runwisp/station-backend/internal/platform/memstate"
	"github.com/runwisp/station-backend/internal/platform/timex"
	"github.com/runwisp/station-backend/internal/services/scheduler/offlinebackoff"
	"github.com/runwisp/station-backend/internal/services/scheduler/terminalize"
	"github.com/runwisp/station-backend/internal/services/scheduler/timeouts"
	"github.com/runwisp/station-backend/internal/services/scheduler/triggers"
)

// Decision is the outcome of Decide for a single pending execution.
type Decision int

const (
	// DecisionDispatch means the row was marked running and the dispatch cmd
	// was published. Caller continues iterating.
	DecisionDispatch Decision = iota
	// DecisionDeferOffline means dispatch_attempts was incremented and
	// dispatch_after pushed out because the runner has no live connection.
	DecisionDeferOffline
	// DecisionDeferQueue means dispatch_after was pushed out by QueueFallback
	// because a concurrencyBehavior=queue task had no free slot (or a
	// terminate task, while its older run stops). Distinct from
	// DecisionDeferOffline so the dispatch metric and the per-cycle summary log
	// don't conflate "runner offline" with "queue is full".
	DecisionDeferQueue
	// DecisionReap means the row exhausted MaxAttempts and was marked crashed.
	DecisionReap
	// DecisionSkipConcurrency means the row was marked skipped because the
	// task's concurrencyBehavior=skip and there was no slot.
	DecisionSkipConcurrency
	// DecisionLostRace means a concurrent claimant moved the row out of
	// `pending` between our read and our guarded mark (wake-lease overlap or
	// a user stop). The slot we claimed was released; nothing was published.
	DecisionLostRace
	// DecisionSkipTaskDisabled means the row was marked skipped because its
	// task was disabled or went out of sync while the row waited.
	DecisionSkipTaskDisabled
)

// String for log fields.
func (d Decision) String() string {
	switch d {
	case DecisionDispatch:
		return "dispatch"
	case DecisionDeferOffline:
		return "defer-offline"
	case DecisionDeferQueue:
		return "defer-queue"
	case DecisionReap:
		return "reap"
	case DecisionSkipConcurrency:
		return "skip-concurrency"
	case DecisionLostRace:
		return "lost-race"
	case DecisionSkipTaskDisabled:
		return "skip-task-disabled"
	default:
		return "unknown"
	}
}

// QueueFallback is the dispatch_after delta applied when a `queue` task can't
// claim a slot. It is only the fallback: the normal wake-up is the sibling's
// terminal, where terminalize.Apply rewinds the runner's queued rows
// (RewindQueuedByRunner) the moment it releases the slot. The fallback
// covers slots freed without a terminal (a lost dispatch race, a counter
// resync) and lost wake bumps.
const QueueFallback = 60 * time.Second

// ExecutionRepo is the per-org execution-mutation surface the dispatcher
// needs. The worker constructs one per orgDB handle and hands it to Decide
// via the Cycle struct. Embeds terminalize.ExecutionRepo so the reap path
// routes through the exactly-once terminal guard.
type ExecutionRepo interface {
	terminalize.ExecutionRepo
	// GetExecutionByID backs the reap branch's terminalize.RunPostEffects
	// call (trigger fan-out walks triggered_by_execution_id via this).
	triggers.ExecutionRepo

	// MarkExecutionDispatched is guarded on status='pending'. rows==0 means
	// a concurrent claimant already moved the row; the caller must release
	// its concurrency slot and must not publish the dispatch cmd.
	// logPath is stored as log_path (a streamed run's chunk prefix).
	MarkExecutionDispatched(ctx context.Context, id, connectionID string, fingerprint *string, expectedTerminalBy *time.Time, ackDeadline time.Time, logPath *string, updatedAt time.Time) (int64, error)
	MarkExecutionRedispatched(ctx context.Context, id, connectionID string, fingerprint *string, ackDeadline time.Time, updatedAt time.Time) (int64, error)
	MarkPendingTerminal(ctx context.Context, id string, status domain.ExecutionStatus, reason domain.EndReason, finishedAt, updatedAt time.Time) (int64, error)
	IncrementDispatchAttempts(ctx context.Context, id string, dispatchAfter, updatedAt time.Time) error
	// DeferQueuePending pushes dispatch_after out WITHOUT bumping
	// dispatch_attempts, for the concurrency queue-wait path, which must not
	// count toward the offline reap threshold.
	DeferQueuePending(ctx context.Context, id string, dispatchAfter, updatedAt time.Time) error
	// MarkExecutionStopping and TerminateCandidateByRunnerTask back
	// concurrencyBehavior=terminate (see terminate).
	terminalize.StopRepo
	TerminateCandidateByRunnerTask(ctx context.Context, runnerID, taskID string) (domain.Execution, error)
}

// RetentionInserter is retention.Inserter's surface: fan-out inserts its
// sibling rows through Insert so retention applies even when one cron tick
// spawns N runs, and the reap branch hands it to RunPostEffects.
type RetentionInserter = triggers.RetentionInserter

// PostEffectsRepos carries the two repos Decide needs only for its reap
// branch's terminalize.RunPostEffects call (retry insert, notification
// publish, trigger fan-out): kept out of the always-needed repo/inserter
// params so the common online-dispatch path doesn't thread fields it never
// touches. The worker's per-org OrgRepos bundle satisfies both.
type PostEffectsRepos struct {
	Tasks    triggers.TaskRepo
	Triggers triggers.TaskTriggerRepo
	Routes   terminalize.RouteChecker
}

// DispatchPublisher is the work-queue publish surface used to ship the
// dispatch cmd to the hub. The concrete impl is wired at the scheduler's
// composition root.
type DispatchPublisher interface {
	PublishDispatchCmd(ctx context.Context, cmd msg.ExecutionDispatchCmd) error
}

// Dispatcher is the cross-org decision engine. It keeps no state across
// processOrg cycles; the per-org repo is supplied at call time.
type Dispatcher struct {
	registry          *memstate.ConnectionRegistry
	concurrency       *memstate.ConcurrencyChecker
	dispatchPublisher DispatchPublisher
	logUploads        bool
	terminalizer      *terminalize.Terminalizer
	ackTimeout        time.Duration
	defaultLogStorage domain.LogStorage
	clock             timex.Clock
	logger            *slog.Logger
}

// Deps groups Dispatcher constructor arguments to keep the call site readable.
type Deps struct {
	Registry          *memstate.ConnectionRegistry
	Concurrency       *memstate.ConcurrencyChecker
	Publisher         core.EventPublisher
	DispatchPublisher DispatchPublisher
	// LogUploads says log object storage is configured: without it every
	// log stays on its runner, whatever mode a task picked.
	LogUploads   bool
	Terminalizer *terminalize.Terminalizer
	AckTimeout   time.Duration // default timeouts.AckTimeout
	// DefaultLogStorage applies when neither the task nor its org picked a
	// log storage mode; "" means archive.
	DefaultLogStorage domain.LogStorage
	Clock             timex.Clock
	Logger            *slog.Logger
}

// New builds a Dispatcher.
func New(d Deps) *Dispatcher {
	logger := d.Logger
	if logger == nil {
		logger = slog.Default()
	}
	if d.AckTimeout <= 0 {
		d.AckTimeout = timeouts.AckTimeout
	}
	term := d.Terminalizer
	if term == nil {
		term = terminalize.New(terminalize.Deps{
			Concurrency: d.Concurrency,
			Publisher:   d.Publisher,
			Clock:       d.Clock,
			Logger:      logger,
		})
	}
	return &Dispatcher{
		registry:          d.Registry,
		concurrency:       d.Concurrency,
		dispatchPublisher: d.DispatchPublisher,
		logUploads:        d.LogUploads,
		terminalizer:      term,
		ackTimeout:        d.AckTimeout,
		defaultLogStorage: d.DefaultLogStorage,
		clock:             d.Clock,
		logger:            logger,
	}
}

// Decide processes a single pending execution against runner+task config
// using the supplied per-org repo. See package doc for the algorithm.
// task.LogStorage arrives with the org's setting already folded in (the
// caller resolves it, see logStorage).
func (d *Dispatcher) Decide(ctx context.Context, repo ExecutionRepo, inserter RetentionInserter, orgID string, exec domain.Execution, task domain.Task, runner domain.Runner, postDeps PostEffectsRepos) (Decision, error) {
	now := d.clock.Now()

