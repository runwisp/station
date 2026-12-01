package taskmgmt

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/msg"
)

// SyncTaskInput is one task in a SyncRunnerTasksInput snapshot. The daemon
// produces these from its TOML config; the station reconciles by (runnerID,
// name).
type SyncTaskInput struct {
	Name        string
	Group       string
	Description string
	// ComposeService is the compose service a [compose.<alias>] block imported
	// the task from; empty for any other task.
	ComposeService      string
	Distribution        domain.Distribution
	ConcurrencyLimit    *int
	ConcurrencyBehavior domain.ConcurrencyBehavior
	MaxQueueSize        *int
	RestartPolicy       domain.RestartPolicy
	RetryDelay          *int
	RetryBackoff        *domain.RetryBackoff
	MaxRetries          *int
	Timeout             *int
	Env                 map[string]string
	GracefulStop        *int
	LogMaxSize          *int64
	LogOnFull           string
	Priority            *int
	Script              json.RawMessage
	InputDefinition     domain.InputDefinition
	InputValues         domain.InputValues
	Enabled             *bool
	// ManualTrigger false: runwisp.toml's manual_trigger = false; no run
	// started by hand and no service control. nil = true.
	ManualTrigger *bool
	Schedules     []ScheduleInput
	// Service-only fields. Kind=="service" marks a daemon-supervised service the
	// daemon syncs up from its TOML [services.*]/[compose.*]. The rest are its
	// restart/instance knobs (milliseconds for the durations). Nil/empty means
	// the field is unset (daemon default).
	Kind              domain.TaskKind
	Instances         *int
	Autostart         *bool
	RestartDelay      *int
	RestartBackoff    *domain.ServiceRestartBackoff
	BackoffResetAfter *int
	// Scheduler knobs from the daemon's TOML (add-only on the wire): CatchUp
	// empty and Jitter/MaxCatchUpRuns nil mean "not sent" (an older daemon, or
	// the key is unset), in which case the stored value is left untouched.
	CatchUp        domain.MissedRunPolicy
	MaxCatchUpRuns *int
	Jitter         *int // milliseconds
}

// maxSyncIDBytes bounds a sync id: daemons send a 16-hex-digit catalog
// hash. maxOrgTasks bounds an org's task rows, trashed ones included:
// twice the 10k tasks one sync may carry. It also bounds the task list,
// which returns them all.
const (
	maxSyncIDBytes    = 128
	maxOrgTasks       = 20_000
	maxPhantomRemoves = 64
)

// syncIngestVersion is folded into the catalog hash a sync records. Bump it
// whenever sync ingestion learns something new (a task kind, a catalog field
// it used to drop): every runner's recorded hash then stops matching, so each
// daemon sends one full sync after the upgrade and its catalog lands with
// what this station now understands.
const syncIngestVersion = 2

// knownTasksHash is the form a daemon's catalog hash is recorded in.
func knownTasksHash(hash string) string {
	return fmt.Sprintf("%d:%s", syncIngestVersion, hash)
}

// TasksHashKnown reports whether hash names the task catalog the runner last
// synced, so its daemon can skip sending it again. Any doubt says no: a sync
// is always safe.
func (s *Service) TasksHashKnown(ctx context.Context, orgID, runnerID, hash string) (bool, error) {
	if hash == "" {
		return false, nil
	}
	var stored string
	err := s.withRepo(ctx, orgID, func(repo Repo) error {
		var err error
		stored, err = repo.GetRunnerTasksHash(ctx, runnerID)
		return err
	})
	return err == nil && stored == knownTasksHash(hash), err
}

// SyncRunnerTasksInput is the full snapshot the daemon sends (tasks:sync)
// when the station doesn't know its catalog and on TOML reload. SyncID is the
// catalog's hash. Any task previously synced for this runner that is not in
// this snapshot (and not matched as a rename) goes to the trash: hidden,
// revived if a later snapshot names it again, purged after the trash grace.
type SyncRunnerTasksInput struct {
	Tasks []SyncTaskInput
	// StationServices are the ids of the station-declared services the
	// daemon holds (tasks:sync services).
	StationServices []string
	SyncID          string
}

// SyncSummary is the response payload, in the summary shape the runner-side
// decoder expects. MarkedOutOfSync counts the tasks this sync trashed; the
// name is the daemon's wire field.
type SyncSummary struct {
	Added           int
	Updated         int
	MarkedOutOfSync int
	Total           int
}

// SyncRunnerTasks reconciles the runner's TOML snapshot with the station DB.
//
// It upserts each incoming task by (orgId, runnerId, name), falling back to a
// rename match (matchRenames), replaces schedules in the same transaction,
// revives trashed tasks the snapshot names again and trashes the TOML tasks
// it no longer names. The provided syncId is stored on every task touched in
// this call for debuggability.
func (s *Service) SyncRunnerTasks(ctx context.Context, orgID, runnerID string, in SyncRunnerTasksInput) (SyncSummary, error) {
	if runnerID == "" {
		return SyncSummary{}, fmt.Errorf("%w: runnerId required", ErrUnknownRunner)
	}

	// The sync id is what marks a task as runner-synced (Sync != nil), and only
	// such a task can go out of sync. Every v1 daemon sends one (the catalog hash).
	if in.SyncID == "" {
		return SyncSummary{}, fmt.Errorf("%w: syncId required", ErrInvalid)
	}
	// The sync id is stamped on every task the sync writes: a daemon's
	// megabyte "hash" would fill the shared database fast.
	if len(in.SyncID) > maxSyncIDBytes {
		return SyncSummary{}, fmt.Errorf("%w: syncId longer than %d bytes", ErrInvalid, maxSyncIDBytes)
	}

	seenNames := make(map[string]struct{}, len(in.Tasks))
	tasks := make([]SyncTaskInput, 0, len(in.Tasks))
	for i := range in.Tasks {
		t := &in.Tasks[i]
		if t.Name == "" {
			return SyncSummary{}, fmt.Errorf("%w: sync task at index %d missing name", ErrInvalid, i)
		}
		if _, dup := seenNames[t.Name]; dup {
			return SyncSummary{}, fmt.Errorf("%w: duplicate task name %q in sync snapshot", ErrInvalid, t.Name)
		}
		seenNames[t.Name] = struct{}{}
		// A task this station can't take, such as one using a value a newer
		// daemon added (protocol rule 4), is left out on its own: the rest of
		// the runner's catalog still syncs.
		if err := normalizeSyncTask(t); err != nil {
			if s.logger != nil {
				s.logger.Warn("taskmgmt: leaving a synced task out", "orgId", orgID, "runnerId", runnerID, "task", t.Name, "err", err)
			}
			continue
		}
		tasks = append(tasks, *t)
	}
	leftOut := len(tasks) < len(in.Tasks)
	in.Tasks = tasks

	now := s.clock.Now().UTC()
	syncIDPtr := nullableString(in.SyncID)

	var (
		summary    SyncSummary
		scheduleEv []scheduleEvent
		renamed    []renameEvent
		phantoms   []string
	)

	if err := s.withRepo(ctx, orgID, func(repo Repo) error {
		return repo.RunInTx(ctx, func(tx Repo) error {
			summary, renamed, phantoms = SyncSummary{}, nil, nil // reset on a retried attempt
			runner, err := tx.GetRunnerByID(ctx, runnerID)
			if err != nil {
				if errors.Is(err, core.ErrNotFound) {
					return ErrUnknownRunner
				}
				return err
			}

			existing, err := tx.ListTasksByRunnerID(ctx, runnerID)
			if err != nil {
				return fmt.Errorf("list runner tasks: %w", err)
			}
			byName := make(map[string]domain.Task, len(existing))
			services := make(map[string]domain.Task)
			for _, t := range existing {
				byName[t.Name] = t
				if t.Kind.IsService() {
					services[t.ID] = t
				}
			}

			matchRenames(in.Tasks, byName)
			// Every name a sync drops goes to the trash for 7 days, so a
			// daemon cycling fresh names would pile up rows without end.
			added := 0
			for _, item := range in.Tasks {
				if _, found := byName[item.Name]; !found {
					added++
				}
			}
			if added > 0 {
				n, err := tx.CountTasks(ctx)
				if err != nil {
					return fmt.Errorf("count tasks: %w", err)
				}
				if int(n)+added > maxOrgTasks {
					return fmt.Errorf("%w: the organization would hold %d tasks, trashed ones included (at most %d)", ErrInvalid, int(n)+added, maxOrgTasks)
				}
			}

			summary.Total = len(in.Tasks) + len(in.StationServices)
			scheduleEv = make([]scheduleEvent, 0, len(in.Tasks))

			for _, item := range in.Tasks {
				prev, found := byName[item.Name]
				task := buildSyncedTask(item, prev, runnerID, syncIDPtr, now, found)

				if found {
					if prev.Name != item.Name {
						renamed = append(renamed, renameEvent{task: task, from: prev.Name})
					}
					updated := prev
					// A daemon re-sends its whole snapshot on every reconnect: write
					// (and count) only the tasks the snapshot actually changed.
					changed := syncChanged(task, prev)
					if changed {
						var err error
						updated, err = tx.UpdateTask(ctx, task)
						if err != nil {
							return fmt.Errorf("update task %q: %w", item.Name, err)
						}
					}
					// When schedules are pinned, the operator's cron set is
					// authoritative: keep it and skip overlaying the TOML schedules.
					if !hasOverride(updated, overrideSchedules) {
						ev, err := reconcileSchedules(ctx, tx, updated.ID, item.Schedules, now)
						if err != nil {
							return err
						}
						if ev.changed {
							scheduleEv = append(scheduleEv, ev)
							changed = true
						}
					}
					if changed {
						summary.Updated++
					}
				} else {
					inserted, err := tx.InsertTask(ctx, task)
					if err != nil {
						return fmt.Errorf("insert task %q: %w", item.Name, err)
					}
					summary.Added++
					schedules, err := insertSchedules(ctx, tx, inserted.ID, item.Schedules, true, now)
					if err != nil {
						return err
					}
					if len(schedules) > 0 {
						scheduleEv = append(scheduleEv, scheduleEvent{
							taskID:  inserted.ID,
							hasNow:  true,
							changed: true,
						})
					}
				}
				delete(byName, item.Name)
			}

			// A station-declared service the daemon holds. It is left as is
			// rather than rebuilt from a TOML-shaped snapshot row, and its sync
			// marker is deliberately NOT stamped: a station-declared service is
			// station-authored (sync stays NULL), so it is addressed by ULID,
			// never goes stale via sync absence, and stays deletable
			// station-side; see domain.Task.ServiceRef, the leftover pass, and the
			// DeleteTask guard. An unknown id is a phantom (the station task was
			// deleted while this daemon was away, so it never got the
			// service:remove): the daemon is told to remove it once the sync
			// commits.
			for _, id := range in.StationServices {
				svc, ok := services[id]
				if !ok {
					phantoms = append(phantoms, id)
					continue
				}
				// Drop the real-name entry so the leftover pass doesn't see a
				// confirmed service as stale.
				delete(byName, svc.Name)
			}

			for _, leftover := range byName {
				// Station-authored tasks (Sync == nil) have no TOML counterpart, so a
				// snapshot that omits them is not evidence of removal: only TOML
				// tasks (Sync != nil) go to the trash, once.
				if leftover.Sync == nil || leftover.Trashed() {
					continue
				}
				trashed := leftover
				trashed.DeletedAt = &now
				trashed.Sync = syncIDPtr
				trashed.UpdatedAt = now
				if _, err := tx.UpdateTask(ctx, trashed); err != nil {
					return fmt.Errorf("trash task %q: %w", leftover.Name, err)
				}
				summary.MarkedOutOfSync++
			}

			// Mirror the snapshot's task names onto the runner row (snapshot
			// order preserved) so GET /runners returns task_names and the
			// dashboard's config-reference dropdown populates.
			runner.TaskNames = make([]string, 0, len(in.Tasks))
			for _, item := range in.Tasks {
				runner.TaskNames = append(runner.TaskNames, item.Name)
			}
			runner.UpdatedAt = now
			if _, err := tx.UpdateRunner(ctx, runner); err != nil {
				return fmt.Errorf("update runner task_names: %w", err)
			}
			// The sync id is the catalog's hash: a reconnect naming it skips
			// the next sync (TasksHashKnown). A catalog still running a deleted
			// service is not recorded, so the next connect syncs again and
			// re-sends a remove the daemon missed. Nor is one with tasks left
			// out: recorded, it would keep them out even after an upgrade
			// taught the station to take them.
			hash := knownTasksHash(in.SyncID)
			if len(phantoms) > 0 || leftOut {
				hash = ""
			}
			if err := tx.SetRunnerTasksHash(ctx, runnerID, hash); err != nil {
				return fmt.Errorf("record tasks hash: %w", err)
			}

			return nil
		})
	}); err != nil {
		return SyncSummary{}, err
	}

	// At most maxPhantomRemoves per sync: a daemon naming thousands of made-up
	// services gets no thousand commands, and its unrecorded hash
	// brings the rest round on its next sync.
	for _, id := range phantoms[:min(len(phantoms), maxPhantomRemoves)] {
		s.publishServiceControl(ctx, orgID, runnerID, domain.ServiceRef{TaskID: id}, "remove")
	}
	for _, ev := range scheduleEv {
		subj := msg.TopicScheduleUpsert(orgID)
		if !ev.hasNow {
			subj = msg.TopicScheduleDelete(orgID)
		}
		s.publishSchedule(ctx, subj, msg.ScheduleEvent{OrgID: orgID, TaskID: ev.taskID})
	}
	// The trash purge is a wake deadline of the org (deleted_at + grace), and an
	// idle org may be parked indefinitely: wake it so its next park includes the
	// new deadline.
	if summary.MarkedOutOfSync > 0 {
		s.bumpWake(ctx, orgID)
	}
	for _, r := range renamed {
		s.recordTask(ctx, orgID, "task.rename", r.task, map[string]any{"from": r.from, "source": "toml"})
	}

	return summary, nil
}

// renameEvent is a task a sync matched under a new runwisp.toml name.
type renameEvent struct {
	task domain.Task
	from string
}

// scheduleEvent is an internal helper: which task to publish for and
// whether the post-sync schedule set is non-empty.
type scheduleEvent struct {
	taskID  string
	hasNow  bool
	changed bool
}

// reconcileSchedules applies the TOML schedule set to an existing task and
// reports whether the set changed (so the caller can emit one event per
// upsert / delete, not per row). An unchanged set writes nothing, which matters
// because the daemon re-sends every task on each reconnect.
func reconcileSchedules(ctx context.Context, tx Repo, taskID string, in []ScheduleInput, now time.Time) (scheduleEvent, error) {
	after, changed, err := replaceSchedules(ctx, tx, taskID, in, true, now)
	if err != nil {
		return scheduleEvent{}, err
	}
	return scheduleEvent{taskID: taskID, hasNow: len(after) > 0, changed: changed}, nil
}

func nullableString(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// normalizeSyncTask fills t's defaults and validates it.
func normalizeSyncTask(t *SyncTaskInput) error {
	if err := validateTaskSize(&t.Description, &t.Script, &t.Env); err != nil {
		return err
	}
	// An empty kind is a plain task.
	if t.Kind != "" && !t.Kind.Valid() {
		return fmt.Errorf("%w: task %q has unknown kind %q", ErrInvalid, t.Name, t.Kind)
	}
	for field, v := range map[string]*int{
		"retryDelay": t.RetryDelay, "timeout": t.Timeout, "gracefulStop": t.GracefulStop,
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
