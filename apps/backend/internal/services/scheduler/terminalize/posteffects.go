package terminalize

import (
	"context"
	"time"

	"github.com/oklog/ulid/v2"

	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/msg"
	"github.com/runwisp/station-backend/internal/services/scheduler/retry"
	"github.com/runwisp/station-backend/internal/services/scheduler/triggers"
)

// PostEffectsDeps groups the per-org repos RunPostEffects needs: the same
// four surfaces every terminal call site already holds on its repo bundle
// (worker.OrgRepos, statewriter.OrgRepos, the disconnect consumer's org
// bundle).
type PostEffectsDeps struct {
	Tasks    triggers.TaskRepo
	Triggers triggers.TaskTriggerRepo
	Execs    triggers.ExecutionRepo
	Inserter triggers.RetentionInserter
	// Routes (optional) gates the notification publish; nil always publishes.
	Routes RouteChecker
}

// RouteChecker reports whether the org has any enabled notification route.
// The delivery consumer drops every event when it has none, so raising one
// would only cost a queue publish plus the consumer's org-DB reads.
type RouteChecker interface {
	HasEnabledNotificationRoutes(ctx context.Context) (bool, error)
}

// Routed reports whether a notification for orgID could be delivered. A nil
// checker or a failed lookup answers true: a spurious publish is dropped by
// the consumer, a skipped one is a lost alert.
func (t *Terminalizer) Routed(ctx context.Context, routes RouteChecker, orgID string) bool {
	if routes == nil {
		return true
	}
	ok, err := routes.HasEnabledNotificationRoutes(ctx)
	if err != nil {
		t.logger.Warn("terminalize: notification route lookup", "orgId", orgID, "err", err)
		return true
	}
	return ok
}

// RunPostEffects runs the terminal-time side effects that must follow a WON
// Apply: a retry-row insert (when the task's restart policy calls for one),
// the notification-raised publish that feeds in-app + outbound alerting, and
// trigger chain fan-out. Call only when Apply reported won=true: a lost
// race already had its effects run by the winner. Triggers fire on the final
// attempt only: a run that inserted a retry hands the chain to that retry,
// so a failure retried into a success never also fires on_failure targets.
//
// Every terminal path runs these, not just the daemon-reported terminal, so
// retry and notifications fire uniformly: a run that hits its own timeout,
// an unacknowledged dispatch given up on, a stop the daemon never confirmed,
// a dispatch reaped after exhausting its attempts, and a crash on runner
// disconnect each alert and retry like a daemon-reported failure. task may be
// a zero value
// (the parent's task was deleted, or the caller's own lookup failed); the
// notification degrades to an empty task name and no retry fires, matching
// domain.Task{}'s zero RestartPolicy.
func (t *Terminalizer) RunPostEffects(ctx context.Context, deps PostEffectsDeps, orgID string, parent domain.Execution, task domain.Task, term Terminal) {
	now := t.clock.Now()
	retried := task.ID != "" && t.maybeRetry(ctx, deps, parent, task, term, now)
	// A service instance that failed to start alerts once, as service.fatal
	// when its daemon gives up, not on every failed attempt.
	quiet := task.Kind.IsService() && term.EndReason == domain.EndReasonStartFailed
	if t.notifier != nil && !quiet && t.Routed(ctx, deps.Routes, orgID) {
		t.emitNotificationRaised(ctx, orgID, parent, task, term, now)
	}
	if retried {
		return
	}

	expandDeps := triggers.ExpandTerminalDeps{
		Triggers: deps.Triggers,
		Tasks:    deps.Tasks,
		Execs:    deps.Execs,
		Inserter: deps.Inserter,
	}
	if _, err := triggers.ExpandTerminal(ctx, expandDeps, t.clock, t.logger, parent, term.Status); err != nil {
		t.logger.Warn("terminalize: trigger expand", "orgId", orgID, "executionId", parent.ID, "err", err)
	}
}

// maybeRetry inserts a retry child when the task's restart policy calls for
// one at this attempt, and reports whether it inserted one. Best-effort: an
// insert failure is logged, never propagated: a missed retry must not fail
// (or roll back) the already committed terminal transition; it counts as no
// retry, so the chain still fires off this final attempt.
func (t *Terminalizer) maybeRetry(ctx context.Context, deps PostEffectsDeps, parent domain.Execution, task domain.Task, term Terminal, now time.Time) bool {
	maxRetries := 0
	if task.MaxRetries != nil {
		maxRetries = *task.MaxRetries
	}
	if !retry.ShouldRetry(task.RestartPolicy, term.Status, retry.Failed(task, term.Status, term.EndReason, term.Report.IsFailure), parent.RetryAttempt, maxRetries) {
		return false
	}
	// A task dropped from its runner's config, or a runner disabled, while this
	// run went does not start another one. A disabled task still retries.
	if ok, err := triggers.CanStart(ctx, deps.Tasks, task); !ok {
		if err != nil {
			t.logger.Warn("terminalize: retry eligibility", "executionId", parent.ID, "err", err)
		}
		return false
	}
	delayMs := retry.DefaultRetryDelayMs
	if task.RetryDelay != nil {
		delayMs = *task.RetryDelay
	}
	delay := retry.Backoff(delayMs, task.RetryBackoff, parent.RetryAttempt)
	dispatchAfter := now.Add(time.Duration(delay) * time.Millisecond)
	parentID := parent.ID
	// A retry replays the parent run: its script, input values (a schedule's
	// or a manual run's overrides, not the task's defaults) and priority, who
	// or which schedule started it, and its place in a trigger chain. Without TriggeredByExecutionID each retry
	// would restart the chain's hop count, so a task that triggers itself on
	// failure could loop past triggers.MaxChainHops.
	child := domain.Execution{
		ID:                     ulid.Make().String(),
		TaskID:                 task.ID,
		RunnerID:               task.RunnerID,
		Script:                 parent.Script,
		InputValues:            parent.InputValues,
		Priority:               parent.Priority,
		ScheduleID:             parent.ScheduleID,
		TriggeredBy:            parent.TriggeredBy,
		TriggeredByExecutionID: parent.TriggeredByExecutionID,
		TriggeredByUserID:      parent.TriggeredByUserID,
		RetryOfExecutionID:     &parentID,
		RetryAttempt:           parent.RetryAttempt + 1,
		DispatchAfter:          &dispatchAfter,
		UpdatedAt:              now,
	}
	if _, err := deps.Inserter.Insert(ctx, child, task); err != nil {
		t.logger.Error("terminalize: insert retry", "executionId", parent.ID, "err", err)
		return false
	}
	return true
}

