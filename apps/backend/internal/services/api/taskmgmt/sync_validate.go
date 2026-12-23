package taskmgmt

import (
	"fmt"

	"github.com/runwisp/station-backend/internal/domain"
)

// syncSnapshot is a validated tasks:sync: the tasks this station takes,
// normalized, and the names of the catalog tasks it leaves out (unreadable
// on the daemon, or not takeable here). A left-out task keeps its existing
// row as it is: it is neither trashed nor taken as the old name of a rename.
type syncSnapshot struct {
	syncID  string
	tasks   []SyncTaskInput
	leftOut map[string]bool
}

// prepareSnapshot validates a sync request and normalizes its tasks. A
// malformed request (no runner, no or oversized sync id, a nameless or
// duplicate task) is refused whole; a single task this station can't take,
// such as one using a value a newer daemon added (protocol rule 4), is left
// out on its own so the rest of the runner's catalog still syncs.
func (s *Service) prepareSnapshot(orgID, runnerID string, in SyncRunnerTasksInput) (syncSnapshot, error) {
	if runnerID == "" {
		return syncSnapshot{}, fmt.Errorf("%w: runnerId required", ErrUnknownRunner)
	}
	// The sync id is what marks a task as runner-synced (Sync != nil), and only
	// such a task can go out of sync. Every v1 daemon sends one (the catalog hash).
	if in.SyncID == "" {
		return syncSnapshot{}, fmt.Errorf("%w: syncId required", ErrInvalid)
	}
	// The sync id is stamped on every task the sync writes: a daemon's
	// megabyte "hash" would fill the shared database fast.
	if len(in.SyncID) > maxSyncIDBytes {
		return syncSnapshot{}, fmt.Errorf("%w: syncId longer than %d bytes", ErrInvalid, maxSyncIDBytes)
	}

	snap := syncSnapshot{
		syncID:  in.SyncID,
		tasks:   make([]SyncTaskInput, 0, len(in.Tasks)),
		leftOut: make(map[string]bool, len(in.LeftOut)),
	}
	for _, name := range in.LeftOut {
		snap.leftOut[name] = true
	}
	seen := make(map[string]struct{}, len(in.Tasks))
	for i := range in.Tasks {
		t := &in.Tasks[i]
		if t.Name == "" {
			return syncSnapshot{}, fmt.Errorf("%w: sync task at index %d missing name", ErrInvalid, i)
		}
		if _, dup := seen[t.Name]; dup {
			return syncSnapshot{}, fmt.Errorf("%w: duplicate task name %q in sync snapshot", ErrInvalid, t.Name)
		}
		seen[t.Name] = struct{}{}
		if err := normalizeSyncTask(t); err != nil {
			if s.logger != nil {
				s.logger.Warn("taskmgmt: leaving a synced task out", "orgId", orgID, "runnerId", runnerID, "task", t.Name, "err", err)
			}
			snap.leftOut[t.Name] = true
			continue
		}
		snap.tasks = append(snap.tasks, *t)
	}
	return snap, nil
}

// normalizeSyncTask fills t's defaults and validates it.
func normalizeSyncTask(t *SyncTaskInput) error {
	// The hub refuses a sync past the spec's size bounds. The script is
	// measured there on the wire: its stored form (a container's env as a
	// list) may run a little larger, and must not be refused for it.
	if err := validateTaskSize(&t.Description, nil, &t.Env); err != nil {
		return err
	}
	// An empty kind is a plain task.
	if t.Kind != "" && !t.Kind.Valid() {
		return fmt.Errorf("%w: task %q has unknown kind %q", ErrInvalid, t.Name, t.Kind)
	}
	for field, v := range map[string]*int{
		"retryDelay": t.RetryDelay, "timeout": t.Timeout, "warnAfter": t.WarnAfter, "gracefulStop": t.GracefulStop,
		"restartDelay": t.RestartDelay, "backoffResetAfter": t.BackoffResetAfter,
	} {
		if v != nil && *v < 0 {
			return fmt.Errorf("%w: task %q has negative %s", ErrInvalid, t.Name, field)
		}
	}

	if t.Distribution == "" {
		t.Distribution = domain.DistributionLoadBalanced
	}
	switch t.ConcurrencyBehavior {
	case "":
		t.ConcurrencyBehavior = domain.ConcurrencyBehaviorQueue
	case "kill":
		// The daemon's on_overlap = "kill" is station's terminate: the
		// newer run stops the one still going.
		t.ConcurrencyBehavior = domain.ConcurrencyBehaviorTerminate
	}
	if t.RestartPolicy == "" {
		t.RestartPolicy = domain.RestartNever
	}
	if err := validateDistribution(t.Distribution); err != nil {
		return err
	}
	if err := validateConcurrencyBehavior(t.ConcurrencyBehavior); err != nil {
		return err
	}
	if err := validateRestartPolicy(t.RestartPolicy); err != nil {
		return err
	}
	if t.RetryBackoff != nil {
		if err := validateRetryBackoff(*t.RetryBackoff); err != nil {
			return err
		}
	}
	if err := validateScheduleInputs(t.Schedules); err != nil {
		return err
	}
	if err := validateCatchUp(&t.CatchUp, t.MaxCatchUpRuns); err != nil {
		return err
	}
	if err := validateJitter(t.Jitter); err != nil {
		return err
	}
	if err := validateInputDefinition(t.InputDefinition); err != nil {
		return err
	}
	// A service is a desired-state workload the daemon supervises; the station
	// never schedules it. A daemon that emits both is malformed: leave the
	// task out rather than silently dropping the schedules.
	if t.Kind.IsService() {
		if len(t.Schedules) > 0 {
			return fmt.Errorf("%w: service %q carries schedules", ErrInvalidService, t.Name)
		}
		if err := validateService(&t.Kind, t.Instances, t.RestartBackoff); err != nil {
			return err
		}
	}
	return nil
}
