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

// expander applies trigger fan-out at terminal time.
type expander struct {
	triggers TaskTriggerRepo
	tasks    TaskRepo
	execs    ExecutionRepo
	inserter RetentionInserter
	clock    timex.Clock
	logger   *slog.Logger
}

// New wires the expander.
func newExpander(triggers TaskTriggerRepo, tasks TaskRepo, execs ExecutionRepo, inserter RetentionInserter, clock timex.Clock, logger *slog.Logger) *expander {
	if logger == nil {
		logger = slog.Default()
	}
	return &expander{
		triggers: triggers,
		tasks:    tasks,
		execs:    execs,
		inserter: inserter,
		clock:    clock,
		logger:   logger,
	}
}

// ExpandTerminalDeps bundles the four org-DB surfaces trigger fan-out needs.
// Every terminal path (worker, statewriter, runner-disconnect) already holds
// these on its per-org repo bundle.
type ExpandTerminalDeps struct {
	Triggers TaskTriggerRepo
	Tasks    TaskRepo
	Execs    ExecutionRepo
	Inserter RetentionInserter
}

// ExpandTerminal stamps exec.Status to status, builds an expander from d, and
// runs trigger fan-out, returning any error (and the inserted children) for
// the caller to log at its own level. It exists so the newExpander(...).Expand(...)
// construction (six positional args) lives in exactly one place; the three
// terminal callers can't drift apart when that signature changes. exec is
// taken by value, so the status stamp never leaks back to the caller.
func ExpandTerminal(ctx context.Context, d ExpandTerminalDeps, clock timex.Clock, logger *slog.Logger, exec domain.Execution, status domain.ExecutionStatus) ([]domain.Execution, error) {
	exec.Status = status
	return newExpander(d.Triggers, d.Tasks, d.Execs, d.Inserter, clock, logger).Expand(ctx, exec)
}

// Expand inserts pending child executions for every enabled, in-sync task
// linked from task_triggers WHERE source_task_id = parent.task_id and the
// condition matches the parent's terminal status. The "always" condition
// fires on any terminal; a stopped or skipped parent matches nothing else.
// Returned executions are the inserted children.
//
// If the chain depth (walking parent.triggered_by_execution_id back) is at
// or beyond MaxChainHops, expansion is skipped and a warn log is emitted.
func (e *expander) Expand(ctx context.Context, parent domain.Execution) ([]domain.Execution, error) {
	if !parent.Status.IsTerminal() {
		return nil, nil
	}
	depth, err := e.chainDepth(ctx, parent)
	if err != nil {
		return nil, fmt.Errorf("triggers: chain depth: %w", err)
	}
	if depth >= MaxChainHops {
		e.logger.Warn("triggers: max chain hops reached, skipping expansion",
			"executionId", parent.ID, "depth", depth)
		return nil, nil
	}

