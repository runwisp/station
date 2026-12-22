// Package triggers expands success/failure trigger chains, enforcing a
// max-hop counter so a self-loop or a long chain can't run away.
package triggers

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/oklog/ulid/v2"

	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/platform/timex"
)

// MaxChainHops caps the depth of a trigger chain.
const MaxChainHops = 10

// TaskTriggerRepo is the trigger-rows surface the expander needs.
type TaskTriggerRepo interface {
	ListTaskTriggersBySource(ctx context.Context, sourceTaskID string) ([]domain.TaskTrigger, error)
}

// TaskRepo is the read surface for task lookups (used to resolve runner_id +
// retry/concurrency settings on the target task) and for the target's runner
// (CanStart).
type TaskRepo interface {
	GetTaskByID(ctx context.Context, id string) (domain.Task, error)
	GetRunnerByID(ctx context.Context, id string) (domain.Runner, error)
}

// CanStart reports whether a new run of task may be created now: the task can
// start runs (domain.Task.CanStartRuns) and its runner is enabled. A disabled
// runner is paused, so a retry or trigger chain aimed at it spawns nothing.
func CanStart(ctx context.Context, tasks TaskRepo, task domain.Task) (bool, error) {
	if !task.CanStartRuns() {
		return false, nil
	}
	runner, err := tasks.GetRunnerByID(ctx, task.RunnerID)
	if err != nil {
		return false, fmt.Errorf("get runner %s: %w", task.RunnerID, err)
	}
	return runner.Enabled, nil
}

// ExecutionRepo lets the expander walk back along
// triggered_by_execution_id to count chain depth.
type ExecutionRepo interface {
	GetExecutionByID(ctx context.Context, id string) (domain.Execution, error)
}

// RetentionInserter writes a new pending execution and applies the task's
// retention rule. Implemented by
// internal/services/scheduler/retention.Inserter. Trigger children go through
// InsertCapped (the target's maxQueueSize applies, as for a cron fire);
// retries and fan-out siblings use Insert.
type RetentionInserter interface {
	Insert(ctx context.Context, exec domain.Execution, task domain.Task) (domain.Execution, error)
	InsertCapped(ctx context.Context, exec domain.Execution, task domain.Task) (domain.Execution, bool, error)
}

// Expander applies trigger fan-out at terminal time.
type Expander struct {
	Triggers TaskTriggerRepo
	Tasks    TaskRepo
	Execs    ExecutionRepo
	Inserter RetentionInserter
	Clock    timex.Clock
	Logger   *slog.Logger
}

// Expand inserts pending child executions for every enabled, in-sync task
// linked from task_triggers WHERE source_task_id = parent.task_id and the
// condition matches the parent's terminal status. The "always" condition
// fires on any terminal; a stopped or skipped parent matches nothing else.
// Returned executions are the inserted children.
//
// If the chain depth (walking parent.triggered_by_execution_id back) is at
// or beyond MaxChainHops, expansion is skipped and a warn log is emitted.
func (e Expander) Expand(ctx context.Context, parent domain.Execution) ([]domain.Execution, error) {
	if !parent.Status.IsTerminal() {
		return nil, nil
	}
	depth, err := e.chainDepth(ctx, parent)
	if err != nil {
		return nil, fmt.Errorf("triggers: chain depth: %w", err)
	}
	if depth >= MaxChainHops {
		e.Logger.Warn("triggers: max chain hops reached, skipping expansion",
			"executionId", parent.ID, "depth", depth)
		return nil, nil
	}

	cond := conditionFor(parent.Status)
	rows, err := e.Triggers.ListTaskTriggersBySource(ctx, parent.TaskID)
	if err != nil {
		return nil, fmt.Errorf("triggers: list: %w", err)
	}

	// One target's failure must not cost the others their run: the parent's
	// terminal is already committed and nothing re-runs this expansion, so
	// every target is tried and the errors are joined.
	now := e.Clock.Now()
	out := make([]domain.Execution, 0, len(rows))
	var errs []error
	for _, tr := range rows {
		if tr.Condition != domain.TaskTriggerAlways && tr.Condition != cond {
			continue
		}
		target, err := e.Tasks.GetTaskByID(ctx, tr.TargetTaskID)
		if err != nil {
			errs = append(errs, fmt.Errorf("triggers: get target task %s: %w", tr.TargetTaskID, err))
			continue
		}
		// Skip targets removed/renamed in the runner's TOML (firing a child for
		// a task the runner no longer has would only produce a doomed
		// execution), disabled ones (disabling a task stops its automatic
		// starts) and those on a disabled runner.
		if !target.Enabled {
			continue
		}
		ok, err := CanStart(ctx, e.Tasks, target)
		if err != nil {
			errs = append(errs, fmt.Errorf("triggers: target %s: %w", tr.TargetTaskID, err))
			continue
		}
		if !ok {
			continue
		}
		child, inserted, err := e.Inserter.InsertCapped(ctx, buildChild(parent, target, cond, now), target)
		if err != nil {
			errs = append(errs, fmt.Errorf("triggers: insert child of %s: %w", tr.TargetTaskID, err))
			continue
		}
		if inserted {
			out = append(out, child)
		}
	}
	return out, errors.Join(errs...)
}

func (e Expander) chainDepth(ctx context.Context, parent domain.Execution) (int, error) {
	depth := 0
	cur := parent
	for cur.TriggeredByExecutionID != nil && depth < MaxChainHops {
		depth++
		next, err := e.Execs.GetExecutionByID(ctx, *cur.TriggeredByExecutionID)
		if err != nil {
			if errors.Is(err, core.ErrNotFound) {
				return depth, nil
			}
			return depth, err
		}
		cur = next
	}
	return depth, nil
}

// conditionFor maps a terminal status to the success/failure condition it
// satisfies. stopped (an operator's or a terminate stop) and skip (never
// ran) are neither: only "always" triggers fire for them.
func conditionFor(status domain.ExecutionStatus) domain.TaskTriggerCondition {
	switch status {
	case domain.ExecutionStatusOK:
		return domain.TaskTriggerOnSuccess
	case domain.ExecutionStatusErr,
		domain.ExecutionStatusCrashed,
		domain.ExecutionStatusTimeout:
		return domain.TaskTriggerOnFailure
	default:
		return ""
	}
}

func buildChild(parent domain.Execution, target domain.Task, cond domain.TaskTriggerCondition, now time.Time) domain.Execution {
	parentID := parent.ID
	// Only a success marks the child success-triggered; anything else
	// (failure, or a stopped/skipped parent firing an "always" trigger) is
	// failure-triggered, as before.
	tc := domain.TriggerCodeFailure
	if cond == domain.TaskTriggerOnSuccess {
		tc = domain.TriggerCodeSuccess
	}
	return domain.Execution{
		ID:                     ulid.Make().String(),
		TaskID:                 target.ID,
		RunnerID:               target.RunnerID,
		Script:                 target.Script,
		InputValues:            map[string]string(target.InputValues),
		Priority:               target.Priority,
		TriggeredBy:            tc,
		TriggeredByExecutionID: &parentID,
		UpdatedAt:              now,
	}
}
