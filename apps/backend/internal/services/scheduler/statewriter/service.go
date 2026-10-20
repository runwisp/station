package statewriter

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/msg"
)

// recordServiceRun records the service instance run ev reports. Its daemon
// started the run on its own, so no row exists until the first update the
// station sees of it; every later one finds it recorded and changes nothing
// here. The row goes in as dispatched, and the running or terminal apply
// that follows treats it like any other run's.
//
// A service the station doesn't know (its runner's task sync hasn't landed
// yet, or it was deleted) records nothing: the update is then dropped like
// any update for an unknown execution.
func (w *Writer) recordServiceRun(ctx context.Context, ev msg.ExecutionUpdateEvent, now time.Time) error {
	r, closeFn, err := w.repos.OpenWriter(ctx, ev.OrgID)
	defer closeFn()
	if err != nil {
		return fmt.Errorf("open org db: %w", err)
	}
	tasks, inserter := r.Tasks, r.Inserter

	// The daemon names a service run's ID, and the ID becomes an object-key
	// segment for its logs: the hub already refuses unsafe ones, this keeps a
	// bad ID from ever becoming a row.
	if !domain.ValidExecutionID(ev.ExecutionID) {
		w.logger.Warn("statewriter: service run with an invalid execution ID", "orgId", ev.OrgID, "runnerId", ev.RunnerID)
		return nil
	}
	svc := ev.Service
	task, err := serviceTask(ctx, tasks, ev.RunnerID, svc.TaskKey)
	if errors.Is(err, core.ErrNotFound) {
		w.logger.Debug("statewriter: run of an unknown service",
			"orgId", ev.OrgID, "runnerId", ev.RunnerID, "service", svc.TaskKey, "executionId", ev.ExecutionID)
		return nil
	}
	if err != nil {
		return fmt.Errorf("get service task: %w", err)
	}
	// Instance numbers run 0..Instances-1; anything past that is a run the
	// service doesn't have (or a daemon minting rows), and a later update
	// records it once the task's instance count catches up.
	instances := 1
	if task.Instances != nil {
		instances = max(*task.Instances, 1)
	}
	if svc.Instance >= instances {
		w.logger.Debug("statewriter: service run past the task's instances",
			"orgId", ev.OrgID, "runnerId", ev.RunnerID, "service", svc.TaskKey, "instance", svc.Instance)
		return nil
	}
	createdAt := now
	if ev.StartedAt != nil {
		createdAt = *ev.StartedAt
	}
	exec := domain.Execution{
		ID:                 ev.ExecutionID,
		TaskID:             task.ID,
		RunnerID:           ev.RunnerID,
		RunnerConnectionID: &svc.ConnectionID,
		ServiceInstance:    &svc.Instance,
		CreatedAt:          createdAt,
	}
	if svc.Fingerprint != "" {
		exec.RunnerConnectionFingerprint = &svc.Fingerprint
	}
	if _, err := inserter.InsertService(ctx, exec, task); err != nil {
		return fmt.Errorf("record service run: %w", err)
	}
	return nil
}

// serviceTask resolves the service a runner's daemon reports as key: a
// synced service by its name, a station-declared one by its task ID (see
// wsserver.ServiceKey). Anything but a service of that runner is not found.
func serviceTask(ctx context.Context, tasks TaskRepo, runnerID, key string) (domain.Task, error) {
	task, err := tasks.GetTaskByRunnerName(ctx, runnerID, key)
	if errors.Is(err, core.ErrNotFound) {
		task, err = tasks.GetTaskByID(ctx, key)
	}
	if err != nil {
		return domain.Task{}, err
	}
	if task.RunnerID != runnerID || !task.Kind.IsService() {
		return domain.Task{}, core.ErrNotFound
	}
	return task, nil
}
