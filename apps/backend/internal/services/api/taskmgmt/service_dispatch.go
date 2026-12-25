package taskmgmt

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/msg"
)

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
	t, err := s.task(ctx, orgID, taskID)
	if err != nil {
		return msg.ServiceControlCmd{}, err
	}
	if !t.Kind.IsService() {
		return msg.ServiceControlCmd{}, fmt.Errorf("%w: task %q is not a service", ErrInvalidService, taskID)
	}
	if t.NoManualTrigger {
		return msg.ServiceControlCmd{}, core.ErrManualTriggerOff
	}
	if !t.Enabled && action != "stop" {
		return msg.ServiceControlCmd{}, fmt.Errorf("%w: this service is disabled; enable it to start it", ErrInvalidService)
	}
	// Persist the operator's intent BEFORE forwarding the action so it holds
	// even when the daemon is offline (the action is a no-op then, but the desired
	// state is what reconcile-on-connect honors once the runner returns). stop →
	// stopped; start/restart → running, a restart with its time so a daemon
	// that is away restarts it once it is back.
	desired := domain.ServiceDesiredRunning
	var restartAt *time.Time
	switch action {
	case "stop":
		desired = domain.ServiceDesiredStopped
	case "restart":
		now := s.clock.Now()
		restartAt = &now
	}
	if err := s.withRepo(ctx, orgID, func(repo Repo) error {
		return repo.SetServiceDesiredState(ctx, t.ID, desired, restartAt)
	}); err != nil {
		return msg.ServiceControlCmd{}, err
	}
	// The control goes straight to the daemon, past any apply still queued in
	// the runner's ordered service stream (a reconnect's reapply, an edit),
	// whose Running was fixed when published and would undo it. Queue one
	// more apply so that stream ends on this choice; applies are idempotent.
	t.DesiredState = desired
	s.publishServiceApply(ctx, orgID, t)
	s.recordTask(ctx, orgID, "service."+action, t, nil)
	return msg.ServiceControlCmd{OrgID: orgID, RunnerID: t.RunnerID, Service: t.ServiceRef(), Action: action}, nil
}

// GetServiceStatus returns the latest supervisor snapshot for a service task,
// or ok=false when none is on hand (the runner is offline so the snapshot
// expired, or the service has never reported). Returns ErrTaskNotFound if the
// task is missing and ErrInvalidService if it is not a service. The snapshot is
// read from the live registry only (never the org DB), mirroring the system-metrics read.
func (s *Service) GetServiceStatus(ctx context.Context, orgID, taskID string) (domain.ServiceStatus, bool, error) {
	t, err := s.task(ctx, orgID, taskID)
	if err != nil {
		return domain.ServiceStatus{}, false, err
	}
	if !t.Kind.IsService() {
		return domain.ServiceStatus{}, false, fmt.Errorf("%w: task %q is not a service", ErrInvalidService, taskID)
	}
	st, ok := s.ServiceStatusOf(orgID, t)
	return st, ok, nil
}

// ServiceStatusOf reads a loaded service task's live snapshot from the
// in-memory registry (no database read), for callers that already hold the
// task, like the tasks list.
func (s *Service) ServiceStatusOf(orgID string, t domain.Task) (domain.ServiceStatus, bool) {
	if !t.Kind.IsService() {
		return domain.ServiceStatus{}, false
	}
	// The snapshot is kept under the service's ServiceRef.Key: read it there,
	// then restamp the station task ULID so the dashboard always sees a stable
	// task identity.
	status, ok := s.status.GetServiceStatus(orgID, t.RunnerID, t.ServiceRef().Key())
	if ok {
		status.TaskID = t.ID
	}
	return status, ok
}

// ServiceTaskKey resolves a station task ULID to the ServiceRef.Key its
// service:status snapshots are kept under. The SSE fan-out resolves this once per stream
// to match incoming live frames against the watched task without a per-event DB
// read. Returns ErrTaskNotFound if the task is missing.
func (s *Service) ServiceTaskKey(ctx context.Context, orgID, taskID string) (string, error) {
	t, err := s.task(ctx, orgID, taskID)
	if err != nil {
		return "", err
	}
	return t.ServiceRef().Key(), nil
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
	if s.publisher == nil || !t.Kind.IsService() || t.RunnerID == "" || t.NoManualTrigger {
		return
	}
	runner, err := core.Query(ctx, s.repo, orgID, func(repo Repo) (domain.Runner, error) {
		return repo.GetRunnerByID(ctx, t.RunnerID)
	})
	if err != nil && !errors.Is(err, core.ErrNotFound) {
		// Without the runner's variables the apply would strip them from the
		// service; the next reconnect re-asserts it instead.
		if s.logger != nil {
			s.logger.Warn("taskmgmt: service apply skipped: runner read failed", "err", err, "orgId", orgID, "taskId", t.ID)
		}
		return
	}
	s.publishServiceApplyTo(ctx, orgID, "", t, runner)
}

// publishServiceApplyTo is publishServiceApply limited to one of the runner's
// daemons (connID; empty means all of them), with the runner's variables and
// secrets at hand.
func (s *Service) publishServiceApplyTo(ctx context.Context, orgID, connID string, t domain.Task, runner domain.Runner) {
	// manual_trigger = false locks a service to its runwisp.toml: its daemon
	// refuses every apply.
	if s.publisher == nil || !t.Kind.IsService() || t.RunnerID == "" || t.NoManualTrigger {
		return
	}
	knobs := t.DaemonKnobs(runner.Env, runner.Secrets)
	secrets, unreadable := s.secrets.OpenAll(knobs.Secrets)
	cmd := msg.ServiceApplyCmd{
		OrgID:        orgID,
		RunnerID:     t.RunnerID,
		ConnectionID: connID,
		// A TOML service by name (the apply merges onto it), else the service
		// the station declares, by ID.
		Service:           t.ServiceRef(),
		Running:           t.Enabled && t.DesiredState == domain.ServiceDesiredRunning,
		Env:               knobs.Env,
		Secrets:           secrets,
		SecretsUnreadable: unreadable,
		GracefulStop:      knobs.GracefulStop,
		LogMaxSize:        knobs.LogMaxSize,
		LogOnFull:         knobs.LogOnFull,
		Failures:          knobs.Failures,
		LogStorage:        s.logStorage(ctx, orgID, t),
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
	// Absent, the daemon keeps a TOML service's own policy and restarts a
	// declared one always. A declared service's never is not sent: an unset
	// policy is stored as never too (CreateTask's default), and the two look
	// the same, so sending it would stop every declared service restarting.
	if hasOverride(t, overrideRestartPolicy) || t.Sync == nil && t.RestartPolicy != domain.RestartNever {
		cmd.RestartPolicy = string(t.RestartPolicy)
	}
	s.publishCmd(ctx, orgID, t.RunnerID, msg.ServiceCmd{Apply: &cmd})
}

// ReapplyServices re-declares every enabled service task owned by a runner on
// its daemon, and stops the disabled ones. Called on runner reconnect: the
// daemon may have restarted and lost its in-memory task registry (including its
// manual-stop flag), so the Station re-asserts both the service definitions AND
// their desired state, so a manual stop survives restart + reconnect and a
// running service comes up on every connecting daemon. Only connID, the daemon that connected, is addressed: the
// runner's other daemons already run their services, and re-sending them a
// start would undo nothing but still churn. A service restarted while that
// daemon was away is restarted there now. Best-effort: a publish failure for
// one service doesn't abort the rest, and the next reconnect re-asserts anyway.
func (s *Service) ReapplyServices(ctx context.Context, orgID, runnerID, connID string) error {
	if runnerID == "" {
		return nil
	}
	var (
		tasks    []domain.Task
		runner   domain.Runner
		restarts []string
	)
	if err := s.withRepo(ctx, orgID, func(repo Repo) error {
		r, err := repo.GetRunnerByID(ctx, runnerID)
		if err != nil && !errors.Is(err, core.ErrNotFound) {
			return err
		}
		runner = r
		got, err := repo.ListTasksByRunnerID(ctx, runnerID)
		if err != nil {
			return err
		}
		tasks = got
		if connID != "" {
			restarts, err = repo.MissedServiceRestarts(ctx, connID)
		}
		return err
	}); err != nil {
		return err
	}
	for _, t := range tasks {
		// A trashed service left the daemon's runwisp.toml: the daemon no
		// longer has it to apply or stop.
		if !t.Kind.IsService() || t.Trashed() {
			continue
		}
		// A disabled service stays down: it is not re-declared, and a daemon
		// that kept it running (a disable while it was offline, or its TOML
		// autostart after a restart) is told to stop it. A stop for a service
		// the daemon doesn't have is a no-op there.
		if !t.Enabled {
			s.publishServiceControlTo(ctx, orgID, t.RunnerID, connID, t.ServiceRef(), "stop")
			continue
		}
		s.publishServiceApplyTo(ctx, orgID, connID, t, runner)
		if slices.Contains(restarts, t.ID) && t.DesiredState == domain.ServiceDesiredRunning && !t.NoManualTrigger {
			s.publishServiceControlTo(ctx, orgID, t.RunnerID, connID, t.ServiceRef(), "restart")
		}
	}
	return nil
}

// maxDroppedRemoves bounds the removes one hello brings: a daemon naming
// thousands of made-up services gets no thousand commands. The rest go on its
// next hello.
const maxDroppedRemoves = 64

// RemoveDroppedServices tears down, on connID only, the station-declared
// services its daemon reported holding in hello (held, by task ID) that the
// station no longer has: deleted while the daemon was away, so it never got
// the service:remove. Every connection reports its own, so two installs
// sharing a runner token each converge on their own.
func (s *Service) RemoveDroppedServices(ctx context.Context, orgID, runnerID, connID string, held []string) error {
	if runnerID == "" || len(held) == 0 {
		return nil
	}
	tasks, err := core.Query(ctx, s.repo, orgID, func(repo Repo) ([]domain.Task, error) {
		return repo.ListTasksByRunnerID(ctx, runnerID)
	})
	if err != nil {
		return err
	}
	// Only a service the station still declares by ID is held by ID: one a
	// runwisp.toml service of the same name adopted is the daemon's by name
	// now, and its old declaration must go.
	known := make(map[string]bool, len(tasks))
	for _, t := range tasks {
		if t.Kind.IsService() && t.ServiceRef().TaskID == t.ID {
			known[t.ID] = true
		}
	}
	removed := 0
	for _, id := range held {
		if known[id] {
			continue
		}
		if removed == maxDroppedRemoves {
			break
		}
		removed++
		s.publishServiceControlTo(ctx, orgID, runnerID, connID, domain.ServiceRef{TaskID: id}, "remove")
	}
	return nil
}

// publishServiceControl sends a start/stop/restart action for an already-applied
// service. Fire-and-forget like publishServiceApplyTo.
func (s *Service) publishServiceControl(ctx context.Context, orgID, runnerID string, svc domain.ServiceRef, action string) {
	s.publishServiceControlTo(ctx, orgID, runnerID, "", svc, action)
}

// publishServiceControlTo is publishServiceControl limited to one of the
// runner's daemons (connID; empty means all of them).
func (s *Service) publishServiceControlTo(ctx context.Context, orgID, runnerID, connID string, svc domain.ServiceRef, action string) {
	if runnerID == "" {
		return
	}
	s.publishCmd(ctx, orgID, runnerID, msg.ServiceCmd{Control: &msg.ServiceControlCmd{
		OrgID:        orgID,
		RunnerID:     runnerID,
		ConnectionID: connID,
		Service:      svc,
		Action:       action,
	}})
}

// publishCmd publishes a runner-pinned command. Failures are logged but
// non-fatal: the data plane is committed already, and the service is
// re-asserted on the runner's next reconnect.
func (s *Service) publishCmd(ctx context.Context, orgID, runnerID string, cmd msg.ServiceCmd) {
	if s.publisher == nil {
		return
	}
	topic := msg.TopicServiceCmd(orgID, runnerID)
	if err := s.publisher.Publish(ctx, topic, cmd); err != nil && s.logger != nil {
		s.logger.Warn("taskmgmt: publish service command failed", "err", err, "topic", topic)
	}
}
