// Package dispatch is the per-execution decision: is the runner reachable,
// does the org have a free concurrency slot, and otherwise what to do.
package dispatch

import (
	"cmp"
	"context"
	"encoding/json"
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
	"github.com/runwisp/station-backend/internal/platform/secretbox"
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
	// logPath is stored as log_path (a streamed run's chunk prefix), script as
	// the command the run started with.
	MarkExecutionDispatched(ctx context.Context, id, connectionID string, fingerprint *string, expectedTerminalBy *time.Time, ackDeadline time.Time, logPath *string, script json.RawMessage, updatedAt time.Time) (int64, error)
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
// and skip branches' post-effects (retry insert, notification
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
	secrets           *secretbox.Box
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
	// Secrets opens task and runner secrets for a dispatch; nil reads every
	// secret as unreadable (the hub then refuses the run).
	Secrets *secretbox.Box
	Clock   timex.Clock
	Logger  *slog.Logger
}

// New builds a Dispatcher.
func New(d Deps) *Dispatcher {
	logger := cmp.Or(d.Logger, slog.Default())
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
		secrets:           d.Secrets,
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

	// 0. A task dropped from its runner's config after this row was queued, or
	// disabled under a queued cron or trigger-chain row, must not start it: end
	// the row as skipped instead.
	if !task.MayStart(exec) {
		return d.skipTaskDisabled(ctx, repo, orgID, exec, now)
	}

	// 1. Offline runner: no live connection.
	conns := d.liveConns(orgID, runner.ID)
	if len(conns) == 0 {
		// Reap only while the runner is still offline: attempts count offline
		// deferrals, so a row whose runner is back dispatches however many it
		// piled up.
		if exec.DispatchAttempts >= offlinebackoff.MaxAttempts {
			return d.reap(ctx, repo, inserter, orgID, exec, task, postDeps)
		}
		// The worker bulk-defers an offline backlog (DeferOfflinePendingByRunner)
		// and only routes a row here when it has already exhausted MaxAttempts
		// (reaped above) or when a runner went offline between the worker's
		// liveness classification and this lookup: a rare per-row defer. No
		// timeline event is written: per-attempt offline deferrals are
		// intentionally not journalled (the live "runner offline, next attempt
		// at X" banner reads dispatch_attempts + dispatch_after straight off the
		// row), which is what kept a large backlog from emitting one
		// execution_events insert per pending per wake.
		next := offlinebackoff.NextDispatchAt(exec.DispatchAttempts, now)
		if err := repo.IncrementDispatchAttempts(ctx, exec.ID, next, now); err != nil {
			return DecisionDeferOffline, fmt.Errorf("dispatch: bump attempts: %w", err)
		}
		d.logger.Debug("execution deferred (offline runner)",
			"orgId", orgID, "executionId", exec.ID,
			"attempts", exec.DispatchAttempts+1, "nextDispatchAt", next)
		return DecisionDeferOffline, nil
	}

	// 2. Concurrency check. TryClaim enforces BOTH the runner-level and the
	// task-level limit atomically in one claim, so either being full
	// returns !ok. The overflow behavior (skip/terminate/queue) is the TASK's:
	// a runner is shared by many tasks, so "what to do when full" is a
	// per-task policy; the runner only sets the shared ceiling.
	runnerLimit := intOrZero(runner.ConcurrencyLimit)
	taskLimit := intOrZero(task.ConcurrencyLimit)
	if !d.concurrency.TryClaim(orgID, runner.ID, task.ID, runnerLimit, taskLimit) {
		switch task.ConcurrencyBehavior {
		case domain.ConcurrencyBehaviorSkip:
			reason := domain.EndReasonConcurrencyLimit
			rows, err := repo.MarkPendingTerminal(ctx, exec.ID, domain.ExecutionStatusSkip, reason, now, now)
			if err != nil {
				return DecisionSkipConcurrency, fmt.Errorf("dispatch: mark skip: %w", err)
			}
			if rows == 0 {
				// No longer pending: another cycle dispatched or ended it
				// first, and that path owns its timeline and alerts.
				return DecisionSkipConcurrency, nil
			}
			terminalize.RecordEvent(ctx, d.logger, repo, exec.ID, now, domain.ExecutionEventSkipped,
				domain.EventDetail("endReason", string(reason)))
			d.terminalizer.Raise(ctx, msg.NotificationRaisedEvent{
				OrgID:       orgID,
				TaskID:      task.ID,
				TaskName:    task.Name,
				ExecutionID: exec.ID,
				RunnerID:    runner.ID,
				Kind:        string(domain.KindRunQueueFull),
				// Same reason on every skip of this task so the inbox / outbound
				// coalescer folds a burst of skips into one entry.
				EndReason: string(reason),
				Detail: fmt.Sprintf("A run was skipped: runner %s is at this task's concurrency limit, and the task skips new runs when it is.",
					runner.ID),
				OccurredAt: now.UnixMilli(),
			})
			exec.Status = domain.ExecutionStatusSkip
			terminalize.ExpandTriggers(ctx, postEffects(repo, inserter, postDeps), d.clock, d.logger, orgID, exec)
			return DecisionSkipConcurrency, nil
		case domain.ConcurrencyBehaviorTerminate:
			return d.terminate(ctx, repo, orgID, exec, task, runner, now)
		default:
			// queue (default): park the row until a slot frees (see
			// QueueFallback).
			return d.parkQueued(ctx, repo, exec, now)
		}
	}

	// 3. Happy path: pick a connection, mark dispatched. The daemon must
	// confirm with the dispatch's ok result (or a running update that lands
	// first) before the ack deadline or the sweep re-publishes / terminalizes.
	// Fan-out starts on the newest and walks the rest below; load-balanced
	// spreads runs over the runner's connections by execution ID.
	// ponytail: hash spread, not least-loaded; count per-connection runs if
	// uneven task lengths pile up on one daemon.
	conn := conns[0]
	if task.Distribution != domain.DistributionFanOut {
		h := fnv.New32a()
		h.Write([]byte(exec.ID))
		conn = conns[h.Sum32()%uint32(len(conns))]
	}
	// The run starts its task as it is now, like the variables and the rest that
	// go out with it: the task may have been fixed, or renamed in its
	// runwisp.toml, while the run waited.
	exec.Script = task.Script
	deadline := timeouts.DeadlineFor(now, task.Timeout, task.GracefulStop)
	if deadline != nil && task.BuildsContainer() {
		*deadline = deadline.Add(timeouts.ContainerBuildGrace)
	}
	rows, err := repo.MarkExecutionDispatched(ctx, exec.ID, conn.ID, conn.Fingerprint, deadline, now.Add(d.ackTimeout), d.dispatchLogPath(orgID, exec.ID, task), exec.Script, now)
	if err != nil {
		// Best-effort release of the slot we just claimed.
		d.concurrency.Release(orgID, runner.ID, task.ID)
		return DecisionDispatch, fmt.Errorf("dispatch: mark dispatched: %w", err)
	}
	if rows == 0 {
		// A concurrent claimant (wake-lease overlap, user stop) moved the row
		// out of `pending` first. Its mark owns the dispatch; releasing our
		// slot and publishing nothing keeps both the counter and the daemon
		// seeing exactly one dispatch.
		d.concurrency.Release(orgID, runner.ID, task.ID)
		d.logger.Info("dispatch lost race; concurrent claimant owns the row",
			"orgId", orgID, "executionId", exec.ID)
		return DecisionLostRace, nil
	}
	d.publishDispatchCmd(ctx, orgID, runner, task, exec, conn)
	terminalize.RecordEvent(ctx, d.logger, repo, exec.ID, now, domain.ExecutionEventDispatched,
		domain.EventDetail("connectionId", conn.ID, "attempt", fmt.Sprint(exec.DispatchAttempts+1)))
	d.logger.Info("dispatched",
		"orgId", orgID,
		"executionId", exec.ID,
		"connId", conn.ID,
		"runnerId", runner.ID,
	)

	// 4. Fan-out: insert and dispatch a sibling execution per remaining
	// connection. A retry is one node's failed run going again, so it runs
	// once: fanning it out too would turn every failed sibling into a new
	// round on every node.
	// ponytail: the retry runs on the newest connection, not necessarily the
	// node that failed; pin it by the parent's fingerprint if that matters.
	if task.Distribution == domain.DistributionFanOut && exec.RetryOfExecutionID == nil && len(conns) > 1 {
		d.fanOutSiblings(ctx, repo, inserter, orgID, exec, task, runner, conns[1:], deadline, now)
	}

	return DecisionDispatch, nil
}

func postEffects(repo ExecutionRepo, inserter RetentionInserter, r PostEffectsRepos) terminalize.PostEffectsDeps {
	return terminalize.PostEffectsDeps{Tasks: r.Tasks, Triggers: r.Triggers, Execs: repo, Inserter: inserter, Routes: r.Routes}
}

// skipTaskDisabled ends a pending execution whose task can no longer start
// runs as skipped/task-disabled. No alert and no triggers: the operator turned
// the task off.
func (d *Dispatcher) skipTaskDisabled(ctx context.Context, repo ExecutionRepo, orgID string, exec domain.Execution, now time.Time) (Decision, error) {
	reason := domain.EndReasonTaskDisabled
	rows, err := repo.MarkPendingTerminal(ctx, exec.ID, domain.ExecutionStatusSkip, reason, now, now)
	if err != nil {
		return DecisionSkipTaskDisabled, fmt.Errorf("dispatch: mark task-disabled skip: %w", err)
	}
	if rows == 1 {
		terminalize.RecordEvent(ctx, d.logger, repo, exec.ID, now, domain.ExecutionEventSkipped,
			domain.EventDetail("endReason", string(reason)))
		d.logger.Info("queued run skipped: task disabled or out of sync",
			"orgId", orgID, "executionId", exec.ID, "taskId", exec.TaskID)
	}
	return DecisionSkipTaskDisabled, nil
}

// reap ends a pending execution whose runner stayed offline through every
// dispatch attempt: crashed/abandoned, with the usual post-effects.
func (d *Dispatcher) reap(ctx context.Context, repo ExecutionRepo, inserter RetentionInserter, orgID string, exec domain.Execution, task domain.Task, postDeps PostEffectsRepos) (Decision, error) {
	term := terminalize.Terminal{
		Status:      domain.ExecutionStatusCrashed,
		EndReason:   domain.EndReasonAbandoned,
		EventKind:   domain.ExecutionEventReaped,
		EventDetail: fmt.Sprintf("exhausted %d dispatch attempts", exec.DispatchAttempts),
		Publish:     true,
	}
	won, err := d.terminalizer.Apply(ctx, repo, orgID, exec, term)
	if err != nil {
		return DecisionReap, fmt.Errorf("dispatch: mark reap: %w", err)
	}
	if won {
		d.terminalizer.RunPostEffects(ctx, postEffects(repo, inserter, postDeps), orgID, exec, task, term)
	}
	d.logger.Warn("execution reaped after max attempts",
		"orgId", orgID, "executionId", exec.ID, "attempts", exec.DispatchAttempts)
	return DecisionReap, nil
}

// Online reports whether the runner has a live connection. The worker calls it
// once per runner per cycle, so it can bulk-defer an entire offline backlog in
// one UPDATE instead of paying per-row Decide cost. Registry ownership stays
// in the Dispatcher: the worker takes no direct dependency on it.
func (d *Dispatcher) Online(orgID, runnerID string) bool {
	return len(d.registry.ListForOrg(orgID, runnerID)) > 0
}

// liveConns returns the runner's live connections newest first
// (domain.NewestConnectionFirst), the order the hub routes in: a dispatch
// goes to the connection the hub would pick for the runner, and fan-out
// walks the rest in the same order.
func (d *Dispatcher) liveConns(orgID, runnerID string) []domain.RunnerConnection {
	conns := d.registry.ListForOrg(orgID, runnerID)
	slices.SortFunc(conns, func(a, b domain.RunnerConnection) int {
		return domain.NewestConnectionFirst(a.ConnectedAt, a.ID, b.ConnectedAt, b.ID)
	})
	return conns
}

// RedispatchUnacked re-targets an unacked dispatched execution at the newest
// live connection of the daemon install it was dispatched to, and
// re-publishes the dispatch cmd. Called by the worker's ack-deadline sweep;
// the daemon dedupes a dispatch by execution ID within one install, so a
// duplicate delivery there is a re-ack, not a duplicate run.
//
// Another install of the same runner has no record of the run: sending it
// there could run it twice if the first install did get it and only the ack
// was lost. So while the original install is offline this reports no
// connection, and the caller waits out its disconnect grace (awaitReconnect).
// Coming back within it, the install's new connection adopts the row and gets
// the next re-send; staying away, the disconnect reconcile ends the row
// connection-lost and its retry is a new execution, free to go to any install.
//
// Returns (true, nil) when the cmd was re-published OR when the row moved on
// concurrently (acked/started/terminal: nothing to reconcile). Returns
// (false, nil) when the install has no live connection; the caller decides
// the terminal fallout.
func (d *Dispatcher) RedispatchUnacked(ctx context.Context, repo ExecutionRepo, orgID string, exec domain.Execution, task domain.Task, runner domain.Runner) (bool, error) {
	conns := d.liveConns(orgID, runner.ID)
	if fp := exec.RunnerConnectionFingerprint; fp != nil && *fp != "" {
		conns = slices.DeleteFunc(conns, func(c domain.RunnerConnection) bool {
			return c.Fingerprint == nil || *c.Fingerprint != *fp
		})
	}
	if len(conns) == 0 {
		return false, nil
	}
	now := d.clock.Now()
	conn := conns[0]
	rows, err := repo.MarkExecutionRedispatched(ctx, exec.ID, conn.ID, conn.Fingerprint, now.Add(d.ackTimeout), now)
	if err != nil {
		return false, fmt.Errorf("dispatch: mark redispatched: %w", err)
	}
	if rows == 0 {
		// Acked / started / terminalized while we were deciding: done.
		return true, nil
	}
	d.publishDispatchCmd(ctx, orgID, runner, task, exec, conn)
	terminalize.RecordEvent(ctx, d.logger, repo, exec.ID, now, domain.ExecutionEventRedispatched,
		domain.EventDetail("connectionId", conn.ID, "ackAttempt", fmt.Sprint(exec.AckAttempts+1)))
	d.logger.Warn("dispatch re-published after ack timeout",
		"orgId", orgID,
		"executionId", exec.ID,
		"connId", conn.ID,
		"ackAttempt", exec.AckAttempts+1,
	)
	return true, nil
}

// logStorage resolves where an execution of task keeps its log: the task's
// mode (with the org's folded in by the caller), else the deployment default.
// Without log storage nothing can be uploaded, so the log stays on the
// runner whatever was picked.
func (d *Dispatcher) logStorage(task domain.Task) domain.LogStorage {
	if !d.logUploads {
		return domain.LogStorageRunner
	}
	return cmp.Or(task.LogStorage, d.defaultLogStorage, domain.LogStorageArchive)
}

// dispatchLogPath is the log_path a dispatch stores: a streamed run's chunk
// prefix, so a run whose runner dies before uploading the archive still
// points at the chunks it did upload. nil for the other modes.
func (d *Dispatcher) dispatchLogPath(orgID, executionID string, task domain.Task) *string {
	if d.logStorage(task) != domain.LogStorageStream {
		return nil
	}
	prefix := logobject.ChunkPrefix(orgID, executionID)
	return &prefix
}

func intOrZero(p *int) int {
	if p == nil {
		return 0
	}
	return *p
}
