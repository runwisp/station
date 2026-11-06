package taskmgmt

import (
	"context"
	"errors"
	"fmt"

	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/msg"
	"github.com/runwisp/station-backend/internal/util"
)

// TaskWithChildren is the read response for GetTask: task + nested schedules
// + nested triggers in one shape.
type TaskWithChildren struct {
	Task      domain.Task
	Schedules []domain.Schedule
	Triggers  []domain.TaskTrigger
	// TargetNames is "runner/name" of each trigger's target task, keyed by
	// task id; set by GetTask only.
	TargetNames map[string]string
	// NextRun and LastRun are the task's soonest next run and newest run;
	// set by GetTask only, nil when there is none.
	NextRun *domain.TaskNextRun
	LastRun *domain.TaskLatestRun
}

// CreateTask inserts a task plus its (optional) schedules and triggers in a
// single transaction. Publishes events.schedule.{orgID}.upsert when at least
// one schedule was attached.
func (s *Service) CreateTask(ctx context.Context, orgID string, in CreateTaskInput) (TaskWithChildren, error) {
	if in.RunnerID == "" {
		return TaskWithChildren{}, fmt.Errorf("%w: runnerId required", ErrUnknownRunner)
	}
	if in.Name == "" {
		return TaskWithChildren{}, fmt.Errorf("taskmgmt: name required")
	}
	if in.Distribution == "" {
		in.Distribution = domain.DistributionLoadBalanced
	}
	if in.ConcurrencyBehavior == "" {
		in.ConcurrencyBehavior = domain.ConcurrencyBehaviorQueue
	}
	if in.RestartPolicy == "" {
		in.RestartPolicy = domain.RestartNever
	}
	if err := validateTaskFields(taskFields{
		Description:         &in.Description,
		Script:              &in.Script,
		Env:                 &in.Env,
		Distribution:        &in.Distribution,
		ConcurrencyBehavior: &in.ConcurrencyBehavior,
		RestartPolicy:       &in.RestartPolicy,
		RetryBackoff:        in.RetryBackoff,
		CatchUp:             &in.CatchUp,
		MaxCatchUpRuns:      in.MaxCatchUpRuns,
		Jitter:              in.Jitter,
		Kind:                &in.Kind,
		Instances:           in.Instances,
		RestartBackoff:      in.RestartBackoff,
		RetentionRuns:       in.RetentionRuns,
		RetentionInterval:   in.RetentionInterval,
		Schedules:           in.Schedules,
		Triggers:            in.Triggers,
		InputDefinition:     &in.InputDefinition,
		Failures:            &in.Failures,
	}); err != nil {
		return TaskWithChildren{}, err
	}
	if err := validateInputValues(in.InputDefinition, in.InputValues); err != nil {
		return TaskWithChildren{}, err
	}
	if in.Kind.IsService() && in.Schedules != nil && len(*in.Schedules) > 0 {
		return TaskWithChildren{}, ErrServiceSchedules
	}
	// A TOML task comes from the runner's sync; a Station copy referencing one
	// would be a second, unmanaged duplicate of it.
	if isConfigScript(in.Script) {
		return TaskWithChildren{}, fmt.Errorf("%w: a Station task can't reference a runwisp.toml task", ErrInvalid)
	}

	now := s.clock.Now().UTC()
	taskID := util.NewULID()
	priority := 0
	if in.Priority != nil {
		priority = *in.Priority
	}
	enabled := true
	if in.Enabled != nil {
		enabled = *in.Enabled
	}

	task := domain.Task{
		ID:                  taskID,
		RunnerID:            in.RunnerID,
		Name:                in.Name,
		Group:               in.Group,
		Description:         in.Description,
		Distribution:        in.Distribution,
		ConcurrencyLimit:    in.ConcurrencyLimit,
		ConcurrencyBehavior: in.ConcurrencyBehavior,
		MaxQueueSize:        in.MaxQueueSize,
		RestartPolicy:       in.RestartPolicy,
		RetryDelay:          in.RetryDelay,
		RetryBackoff:        in.RetryBackoff,
		MaxRetries:          in.MaxRetries,
		Timeout:             in.Timeout,
		Env:                 in.Env,
		GracefulStop:        in.GracefulStop,
		LogMaxSize:          in.LogMaxSize,
		LogOnFull:           in.LogOnFull,
		LogStorage:          in.LogStorage,
		Failures:            in.Failures,
		CatchUp:             in.CatchUp,
		MaxCatchUpRuns:      in.MaxCatchUpRuns,
		Jitter:              in.Jitter,
		Kind:                in.Kind,
		Instances:           in.Instances,
		Autostart:           in.Autostart,
		DesiredState:        initialDesiredState(in.Kind, in.Autostart),
		RestartDelay:        in.RestartDelay,
		RestartBackoff:      in.RestartBackoff,
		BackoffResetAfter:   in.BackoffResetAfter,
		Priority:            priority,
		Script:              in.Script,
		Enabled:             enabled,
		InputDefinition:     in.InputDefinition,
		InputValues:         in.InputValues,
		RetentionRuns:       in.RetentionRuns,
		RetentionInterval:   in.RetentionInterval,
		UpdatedAt:           now,
	}

