package taskmgmt

import (
	"context"
	"fmt"

	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/msg"
)

// serviceTaskKey returns the identifier a runner's daemon knows a service by:
// the value the station puts in a service:apply / service:control taskId and the
// key its status snapshot lands under. Two shapes:
//
//   - A TOML-synced service (Sync != nil) is addressed by its bare name: the
//     daemon registered it under that name from its own config, so
//     resolveServiceTarget hits it literally and merges the station overlay onto
//     the live definition.
//   - A station-declared service (Sync == nil) is addressed by its ULID, and the
//     daemon reports its status under it.
//
// This is why a station-declared service must keep Sync == nil even after the
// daemon lists it in tasks.sync: its identity is
// the ULID, not its display name.
func serviceTaskKey(t domain.Task) string {
	if t.Sync != nil {
		return t.Name
	}
	return t.ID
}

// initialDesiredState seeds a new service's persisted desired-state from its
// autostart flag: an autostart service is born running, otherwise stopped.
// Non-service tasks get the empty state (the column stays NULL).
func initialDesiredState(kind domain.TaskKind, autostart bool) domain.ServiceDesiredState {
	if !kind.IsService() {
		return ""
	}
	if autostart {
		return domain.ServiceDesiredRunning
	}
	return domain.ServiceDesiredStopped
}

// ControlService records a start/stop/restart of an already-applied service
// and returns the command for the caller to send to the runner's daemons
// (req.service.control, which answers with each daemon's result). It
// validates the action and that the task is a service first. Returns
// ErrTaskNotFound if the task is missing and ErrInvalidService if the task is
// not a service or the action is unknown.
func (s *Service) ControlService(ctx context.Context, orgID, taskID, action string) (msg.ServiceControlCmd, error) {
	switch action {
	case "start", "stop", "restart":
	default:
		return msg.ServiceControlCmd{}, fmt.Errorf("%w: unknown action %q", ErrInvalidService, action)
	}
	var t domain.Task
	if err := s.withRepo(ctx, orgID, func(repo Repo) error {
		got, err := requireTask(ctx, repo, taskID)
		if err != nil {
			return err
		}
		t = got
		return nil
	}); err != nil {
		return msg.ServiceControlCmd{}, err
	}
	if !t.Kind.IsService() {
		return msg.ServiceControlCmd{}, fmt.Errorf("%w: task %q is not a service", ErrInvalidService, taskID)
	}
	if !t.Enabled && action != "stop" {
		return msg.ServiceControlCmd{}, fmt.Errorf("%w: this service is disabled; enable it to start it", ErrInvalidService)
	}
	// Persist the operator's intent BEFORE forwarding the action so it holds
	// even when the daemon is offline (the action is a no-op then, but the desired
	// state is what reconcile-on-connect honors once the runner returns). stop →
	// stopped; start/restart → running.
	desired := domain.ServiceDesiredRunning
	if action == "stop" {
		desired = domain.ServiceDesiredStopped
	}
	if err := s.withRepo(ctx, orgID, func(repo Repo) error {
		return repo.SetServiceDesiredState(ctx, t.ID, desired)
	}); err != nil {
		return msg.ServiceControlCmd{}, err
	}
	s.recordTask(ctx, orgID, "service."+action, t, nil)
	return msg.ServiceControlCmd{OrgID: orgID, RunnerID: t.RunnerID, TaskID: serviceTaskKey(t), Action: action}, nil
}

// GetServiceStatus returns the latest supervisor snapshot for a service task,
// or ok=false when none is on hand (the runner is offline so the snapshot
// expired, or the service has never reported). Returns ErrTaskNotFound if the
// task is missing and ErrInvalidService if it is not a service. The snapshot is
// read from the live registry only (never the org DB), mirroring the system-metrics read.
func (s *Service) GetServiceStatus(ctx context.Context, orgID, taskID string) (domain.ServiceStatus, bool, error) {
	var t domain.Task
	if err := s.withRepo(ctx, orgID, func(repo Repo) error {
		got, err := requireTask(ctx, repo, taskID)
		if err != nil {
			return err
		}
		t = got
		return nil
	}); err != nil {
		return domain.ServiceStatus{}, false, err
	}
	if !t.Kind.IsService() {
		return domain.ServiceStatus{}, false, fmt.Errorf("%w: task %q is not a service", ErrInvalidService, taskID)
	}
	return s.ServiceStatusOf(ctx, orgID, t)
}

// ServiceStatusOf reads a loaded service task's live snapshot from the
// in-memory registry (no database read), for callers that already hold the
// task, like the tasks list.
func (s *Service) ServiceStatusOf(ctx context.Context, orgID string, t domain.Task) (domain.ServiceStatus, bool, error) {
	if !t.Kind.IsService() {
		return domain.ServiceStatus{}, false, nil
	}
	// The daemon keys its status snapshot by the same name it is addressed by
	// (bare name for a TOML-synced service, ULID for a station-declared one).
	// Read under that key, then restamp
	// the station task ULID so the dashboard always sees a stable task identity.
	status, ok, err := s.status.GetServiceStatus(ctx, orgID, t.RunnerID, serviceTaskKey(t))
	if err != nil || !ok {
		return status, ok, err
	}
	status.TaskID = t.ID
	return status, true, nil
}

// ServiceTaskKey resolves a station task ULID to the key the runner's daemon
// reports its service:status under (bare name for a TOML-synced service, the
// ULID for a station-declared one). The SSE fan-out resolves this once per stream
// to match incoming live frames against the watched task without a per-event DB
// read. Returns ErrTaskNotFound if the task is missing.
func (s *Service) ServiceTaskKey(ctx context.Context, orgID, taskID string) (string, error) {
	var key string
	if err := s.withRepo(ctx, orgID, func(repo Repo) error {
		t, err := requireTask(ctx, repo, taskID)
		if err != nil {
			return err
		}
		key = serviceTaskKey(t)
		return nil
	}); err != nil {
		return "", err
	}
	return key, nil
}

