package taskmgmt

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"time"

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

// RunnerError is an error on one runner of a request that spans several, so
// the caller can say which runner refused.
type RunnerError struct {
	RunnerID string
	Err      error
}

func (e *RunnerError) Error() string { return "runner " + e.RunnerID + ": " + e.Err.Error() }
func (e *RunnerError) Unwrap() error { return e.Err }

// maxCreateRunners caps the runners one create spans.
const maxCreateRunners = 200

// CreateTask inserts the task, with its (optional) schedules and triggers, on
// each of in.RunnerIDs, all in one transaction: a runner that refuses rolls
// back every copy. Returns the copies in RunnerIDs order. Publishes
// events.schedule.{orgID}.upsert for each copy with a schedule.
func (s *Service) CreateTask(ctx context.Context, orgID string, in CreateTaskInput) ([]TaskWithChildren, error) {
	if err := prepareCreate(&in); err != nil {
		return nil, err
	}
	var err error
	if in.sealed, err = s.sealPatch(in.Secrets); err != nil {
		return nil, err
	}
	now := s.clock.Now().UTC()
	task := newTask(in, now)
	// Minted outside the transaction so a retried attempt reuses them.
	ids := make([]string, len(in.RunnerIDs))
	for i := range ids {
		ids[i] = util.NewULID()
	}

	var out []TaskWithChildren
	if err := s.withRepo(ctx, orgID, func(repo Repo) error {
		return repo.RunInTx(ctx, func(tx Repo) error {
			out = make([]TaskWithChildren, 0, len(in.RunnerIDs)) // reset on a retried attempt
			if n, err := tx.CountTasks(ctx); err != nil {
				return err
			} else if n+int64(len(in.RunnerIDs)) > maxOrgTasks {
				return fmt.Errorf("%w: the organization already holds %d tasks, trashed ones included (at most %d)", ErrInvalid, n, maxOrgTasks)
			}
			secrets, err := createSecrets(ctx, tx, in)
			if err != nil {
				return err
			}
			for i, runnerID := range in.RunnerIDs {
				t := task
				t.ID, t.RunnerID, t.Secrets = ids[i], runnerID, secrets
				created, err := createOnRunner(ctx, tx, t, in, now)
				if err != nil {
					if len(in.RunnerIDs) > 1 || errors.Is(err, ErrRunnerCantRun) {
						return &RunnerError{RunnerID: runnerID, Err: err}
					}
					return err
				}
				out = append(out, created)
			}
			return nil
		})
	}); err != nil {
		return nil, err
	}

	for _, c := range out {
		if len(c.Schedules) > 0 {
			s.publishSchedule(ctx, orgID, c.Task.ID, true)
		}
		// Declare the service on its runner's daemon; its desired state was
		// seeded from Autostart.
		if c.Task.Kind.IsService() {
			s.publishServiceApply(ctx, orgID, c.Task)
		}
		var details map[string]any
		if len(c.Task.Secrets) > 0 {
			details = map[string]any{"secrets": map[string]any{"set": slices.Sorted(maps.Keys(c.Task.Secrets))}}
		}
		s.recordTask(ctx, orgID, "task.create", c.Task, details)
	}
	return out, nil
}

// createSecrets is the secrets a create gives each copy: the duplicated
// task's, under the create's patch, checked against its variables.
func createSecrets(ctx context.Context, tx Repo, in CreateTaskInput) (map[string]string, error) {
	t := domain.Task{Env: in.Env}
	if in.CopySecretsFrom != "" {
		src, err := requireTask(ctx, tx, in.CopySecretsFrom)
		if err != nil {
			return nil, fmt.Errorf("copy secrets: %w", err)
		}
		t.Secrets = src.Secrets
	}
	if err := applySecrets(&t, in.sealed); err != nil {
		return nil, err
	}
	return t.Secrets, nil
}

// prepareCreate checks a create's runners and fields, and fills in the
// defaults it leaves empty.
func prepareCreate(in *CreateTaskInput) error {
	if len(in.RunnerIDs) == 0 {
		return fmt.Errorf("%w: runnerId required", ErrUnknownRunner)
	}
	if len(in.RunnerIDs) > maxCreateRunners {
		return fmt.Errorf("%w: a task is created on at most %d runners at once", ErrInvalid, maxCreateRunners)
	}
	seen := make(map[string]bool, len(in.RunnerIDs))
	for _, id := range in.RunnerIDs {
		if id == "" {
			return fmt.Errorf("%w: runnerId required", ErrUnknownRunner)
		}
		if seen[id] {
			return fmt.Errorf("%w: runner %s is listed twice", ErrInvalid, id)
		}
		seen[id] = true
	}
	if in.Name == "" {
		return fmt.Errorf("taskmgmt: name required")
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
	if err := validateTaskFields(UpdateTaskInput{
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
		return err
	}
	if err := validateInputValues(in.InputDefinition, in.InputValues); err != nil {
		return err
	}
	if in.Kind.IsService() && in.Schedules != nil && len(*in.Schedules) > 0 {
		return ErrServiceSchedules
	}
	// A TOML task comes from the runner's sync; a Station copy referencing one
	// would be a second, unmanaged duplicate of it.
	if domain.IsConfigScript(in.Script) {
		return fmt.Errorf("%w: a Station task can't reference a runwisp.toml task", ErrInvalid)
	}
	return nil
}

// newTask is the task a create inserts on each runner, without its id and
// runner.
func newTask(in CreateTaskInput, now time.Time) domain.Task {
	priority := 0
	if in.Priority != nil {
		priority = *in.Priority
	}
	enabled := true
	if in.Enabled != nil {
		enabled = *in.Enabled
	}

	return domain.Task{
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
}

// createOnRunner inserts one runner's copy of a new task, inside CreateTask's
// transaction.
func createOnRunner(ctx context.Context, tx Repo, task domain.Task, in CreateTaskInput, now time.Time) (TaskWithChildren, error) {
	var out TaskWithChildren
	runner, err := tx.GetRunnerByID(ctx, task.RunnerID)
	if err != nil {
		return out, core.NotFoundAs(err, ErrUnknownRunner)
	}
	// The daemon would reject every dispatch of it.
	if runner.StationDispatch != nil && !*runner.StationDispatch {
		return out, ErrStationDispatchOff
	}
	if err := checkRunnerCanRun(runner, task.Script); err != nil {
		return out, err
	}
	if err := checkNameFree(ctx, tx, task.RunnerID, task.Name); err != nil {
		return out, err
	}
	created, err := tx.InsertTask(ctx, task)
	if err != nil {
		return out, fmt.Errorf("insert task: %w", err)
	}
	out.Task = created
	if in.Schedules != nil {
		if out.Schedules, err = insertSchedules(ctx, tx, created.ID, *in.Schedules, false, now); err != nil {
			return out, err
		}
	}
	if in.Triggers != nil {
		if out.Triggers, err = insertTriggers(ctx, tx, created.ID, *in.Triggers); err != nil {
			return out, err
		}
	}
	return out, nil
}

// checkRunnerCanRun refuses script on a runner whose newest connection said
// it can't run the script's type: every run of it would be rejected. A runner
// that never said (it never connected) may still gain it, so it is let be.
func checkRunnerCanRun(runner domain.Runner, script json.RawMessage) error {
	typ := domain.ScriptType(script)
	b := runner.Backend(typ)
	if b == nil || b.Available {
		return nil
	}
	reason := "it reports it unavailable"
	if b.Reason != nil && *b.Reason != "" {
		reason = *b.Reason
	}
	return fmt.Errorf("%w: runner %s can't run %s scripts: %s", ErrRunnerCantRun, runner.ID, typ, reason)
}

// publishSchedule announces a task's changed schedules (scheduled: it has any
// left) and bumps the org's wake. Publish failures are logged but non-fatal:
// the data plane is committed already.
func (s *Service) publishSchedule(ctx context.Context, orgID, taskID string, scheduled bool) {
	topic := msg.TopicScheduleDelete(orgID)
	if scheduled {
		topic = msg.TopicScheduleUpsert(orgID)
	}
	s.bumpWake(ctx, orgID)
	if err := s.publisher.Publish(ctx, topic, msg.ScheduleEvent{OrgID: orgID, TaskID: taskID}); err != nil {
		if s.logger != nil {
			s.logger.Warn("taskmgmt: publish schedule event failed",
				"err", err, "topic", topic, "taskId", taskID)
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
