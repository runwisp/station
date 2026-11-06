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

// publishServiceApplyTo declares (or re-declares) a service on its runner's
// daemons, or only on connID when it is set. Called after a service task is created or updated, and by the
// reconcile-on-connect path. Fire-and-forget on the message bus: Hub forwards a
// service:apply frame to the runner if it is connected; an offline
// runner is a silent no-op, re-asserted on the next reconnect. A
// non-service task is a no-op (station only declares services).
//
// The apply carries the service's whole desired state, so the daemon runs it
// exactly when it is enabled and its persisted desired_state is running.
func (s *Service) publishServiceApply(ctx context.Context, orgID string, t domain.Task) {
	s.publishServiceApplyTo(ctx, orgID, "", t)
}

// publishServiceApplyTo is publishServiceApply limited to one of the runner's
// daemons (connID; empty means all of them).
func (s *Service) publishServiceApplyTo(ctx context.Context, orgID, connID string, t domain.Task) {
	if s.publisher == nil || !t.Kind.IsService() || t.RunnerID == "" {
		return
	}
	key := serviceTaskKey(t)
	knobs := t.DaemonKnobs()
	cmd := msg.ServiceApplyCmd{
		OrgID:        orgID,
		RunnerID:     t.RunnerID,
		ConnectionID: connID,
		// The daemon resolves taskId as a bare name (a TOML service: merge) or
		// a ULID (the service it declared).
		TaskID:       key,
		Running:      t.Enabled && t.DesiredState == domain.ServiceDesiredRunning,
		Env:          knobs.Env,
		GracefulStop: knobs.GracefulStop,
		LogMaxSize:   knobs.LogMaxSize,
		LogOnFull:    knobs.LogOnFull,
		Failures:     knobs.Failures,
	}
	// Send the script only when the station owns a runnable def: a station-declared
	// service (Sync == nil; the daemon has no TOML command to keep) or a
	// TOML-synced service whose command the operator overrode. Otherwise t.Script
	// is a config reference, not a runnable def: omit it so the daemon's
	// mergeServiceApply keeps the live TOML command.
	if t.Sync == nil || hasOverride(t, overrideScript) {
		cmd.Script = t.Script
	}
	if t.Instances != nil {
		cmd.Instances = *t.Instances
	}
	cmd.RestartDelay = t.RestartDelay
	cmd.BackoffResetAfter = t.BackoffResetAfter
	if t.RestartBackoff != nil {
		cmd.RestartBackoff = string(*t.RestartBackoff)
	}
	s.publishCmd(ctx, msg.TopicServiceApply(orgID, t.RunnerID), cmd)
}

// ReapplyServices re-declares every enabled service task owned by a runner on
// its daemon, and stops the disabled ones. Called on runner reconnect: the
// daemon may have restarted and lost its in-memory task registry (including its
// manual-stop flag), so the Station re-asserts both the service definitions AND
// their desired state, so a manual stop survives restart + reconnect and a
// running service comes up on every connecting daemon. Only connID, the daemon that connected, is addressed: the
// runner's other daemons already run their services, and re-sending them a
// start would undo nothing but still churn. Best-effort: a publish failure for
// one service doesn't abort the rest, and the next reconnect re-asserts anyway.
func (s *Service) ReapplyServices(ctx context.Context, orgID, runnerID, connID string) error {
	if runnerID == "" {
		return nil
	}
	var tasks []domain.Task
	if err := s.withRepo(ctx, orgID, func(repo Repo) error {
		got, err := repo.ListTasksByRunnerID(ctx, runnerID)
		if err != nil {
			return err
		}
		tasks = got
		return nil
	}); err != nil {
		return err
	}
	for _, t := range tasks {
		if !t.Kind.IsService() {
			continue
		}
		// A disabled service stays down: it is not re-declared, and a daemon
		// that kept it running (a disable while it was offline, or its TOML
		// autostart after a restart) is told to stop it. A stop for a service
		// the daemon doesn't have is a no-op there.
		if !t.Enabled {
			s.publishServiceControlTo(ctx, orgID, t.RunnerID, connID, serviceTaskKey(t), "stop")
			continue
		}
		s.publishServiceApplyTo(ctx, orgID, connID, t)
	}
	return nil
}

// publishServiceControl sends a start/stop/restart action for an already-applied
// service. Fire-and-forget like publishServiceApplyTo.
func (s *Service) publishServiceControl(ctx context.Context, orgID, runnerID, taskID, action string) {
	s.publishServiceControlTo(ctx, orgID, runnerID, "", taskID, action)
}

// publishServiceControlTo is publishServiceControl limited to one of the
// runner's daemons (connID; empty means all of them).
func (s *Service) publishServiceControlTo(ctx context.Context, orgID, runnerID, connID, taskID, action string) {
	if runnerID == "" {
		return
	}
	s.publishCmd(ctx, msg.TopicServiceControl(orgID, runnerID), msg.ServiceControlCmd{
		OrgID:        orgID,
		RunnerID:     runnerID,
		ConnectionID: connID,
		TaskID:       taskID,
		Action:       action,
	})
}

// publishCmd publishes a runner-pinned command. Failures are logged but
// non-fatal: the data plane is committed already, and the service is
// re-asserted on the runner's next reconnect.
func (s *Service) publishCmd(ctx context.Context, topic string, payload any) {
	if err := s.publisher.Publish(ctx, topic, payload); err != nil && s.logger != nil {
		s.logger.Warn("taskmgmt: publish service command failed", "err", err, "topic", topic)
	}
}
