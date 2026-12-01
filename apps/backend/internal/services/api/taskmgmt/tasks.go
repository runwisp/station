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
	if domain.IsConfigScript(in.Script) {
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

	var (
		out      TaskWithChildren
		hadSched bool
	)
	if err := s.withRepo(ctx, orgID, func(repo Repo) error {
		return repo.RunInTx(ctx, func(tx Repo) error {
			out, hadSched = TaskWithChildren{}, false // reset on a retried attempt
			runner, err := tx.GetRunnerByID(ctx, in.RunnerID)
			if err != nil {
				if errors.Is(err, core.ErrNotFound) {
					return ErrUnknownRunner
				}
				return err
			}
			// The daemon would reject every dispatch of it.
			if runner.StationDispatch != nil && !*runner.StationDispatch {
				return ErrStationDispatchOff
			}
			if err := checkNameFree(ctx, tx, in.RunnerID, in.Name); err != nil {
				return err
			}
			if n, err := tx.CountTasks(ctx); err != nil {
				return err
			} else if n >= maxOrgTasks {
				return fmt.Errorf("%w: the organization already holds %d tasks, trashed ones included (at most %d)", ErrInvalid, n, maxOrgTasks)
			}

			created, err := tx.InsertTask(ctx, task)
			if err != nil {
				return fmt.Errorf("insert task: %w", err)
			}
			out.Task = created

			if in.Schedules != nil {
				schedules, err := insertSchedules(ctx, tx, created.ID, *in.Schedules, false, now)
				if err != nil {
					return err
				}
				out.Schedules = schedules
				hadSched = len(schedules) > 0
			}
			if in.Triggers != nil {
				triggers, err := insertTriggers(ctx, tx, created.ID, *in.Triggers)
				if err != nil {
					return err
				}
				out.Triggers = triggers
			}
			return nil
		})
	}); err != nil {
		return TaskWithChildren{}, err
	}

	if hadSched {
		s.publishSchedule(ctx, msg.TopicScheduleUpsert(orgID), msg.ScheduleEvent{OrgID: orgID, TaskID: out.Task.ID})
	}
	// Declare the service on its runner's daemon; its desired state was seeded
	// from Autostart.
	if out.Task.Kind.IsService() {
		s.publishServiceApply(ctx, orgID, out.Task)
	}
	s.recordTask(ctx, orgID, "task.create", out.Task, nil)
	return out, nil
}

// publishSchedule fires a schedule event and bumps the org's wake. Publish
// failures are logged but non-fatal: the data plane is committed already.
func (s *Service) publishSchedule(ctx context.Context, topic string, payload msg.ScheduleEvent) {
	s.bumpWake(ctx, payload.OrgID)
	if err := s.publisher.Publish(ctx, topic, payload); err != nil {
		if s.logger != nil {
			s.logger.Warn("taskmgmt: publish schedule event failed",
				"err", err, "topic", topic, "taskId", payload.TaskID)
		}
	}
}

// bumpWake makes the scheduler re-evaluate the org now. The events.schedule
// publish alone is a best-effort topic: with no scheduler subscribed (e.g.
// during startup) it is dropped, and an idle org stays parked indefinitely.
// The wake index is not lossy, so the bump survives. The event stays too: its
// subscriber nudges the scheduler's idle worker. Best-effort like the publish.
func (s *Service) bumpWake(ctx context.Context, orgID string) {
	if err := s.wake.Bump(ctx, orgID, s.clock.Now().UnixMilli()); err != nil && s.logger != nil {
		s.logger.Warn("taskmgmt: wake bump failed", "err", err, "orgId", orgID)
	}
}
