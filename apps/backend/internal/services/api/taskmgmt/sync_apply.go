package taskmgmt

import (
	"context"
	"fmt"
	"time"

	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/domain"
)

// syncResult is what one sync wrote: the summary the daemon gets back and the
// events to publish once the transaction commits.
type syncResult struct {
	summary   SyncSummary
	schedules []scheduleEvent
	renamed   []renameEvent
	// adopted lists station-declared services a runwisp.toml task of the same
	// name took over.
	adopted []string
	// firesMoved says a schedule's next fire came forward (shortenJitter).
	firesMoved bool
}

// renameEvent is a task a sync matched under a new runwisp.toml name.
type renameEvent struct {
	task domain.Task
	from string
}

// scheduleEvent is which task to publish a schedule event for, and whether
// its post-sync schedule set is non-empty (upsert) or empty (delete).
type scheduleEvent struct {
	taskID  string
	hasNow  bool
	changed bool
}

// syncApply is one attempt at applying a snapshot inside a transaction. It
// holds everything the attempt builds, so a retried attempt starts from a
// fresh syncApply (RunInTx closures may run more than once).
type syncApply struct {
	tx       Repo
	runnerID string
	syncID   *string
	now      time.Time
	res      syncResult
}

// applySync reconciles the runner's tasks with snap inside tx: it upserts each
// snapshot task by name (or as a rename), trashes the runner's TOML tasks the
// snapshot no longer names, and records the catalog on the runner row.
func applySync(ctx context.Context, tx Repo, runnerID string, snap syncSnapshot, syncID *string, now time.Time) (syncResult, error) {
	a := &syncApply{tx: tx, runnerID: runnerID, syncID: syncID, now: now}
	runner, err := tx.GetRunnerByID(ctx, runnerID)
	if err != nil {
		return syncResult{}, core.NotFoundAs(err, ErrUnknownRunner)
	}
	byName, err := a.existingByName(ctx, snap.leftOut)
	if err != nil {
		return syncResult{}, err
	}
	matchRenames(snap.tasks, byName)
	if err := a.checkTaskCap(ctx, snap.tasks, byName); err != nil {
		return syncResult{}, err
	}

	a.res.summary.Total = len(snap.tasks)
	a.res.schedules = make([]scheduleEvent, 0, len(snap.tasks))
	for _, item := range snap.tasks {
		if prev, found := byName[item.Name]; found {
			err = a.update(ctx, item, prev)
		} else {
			err = a.insert(ctx, item)
		}
		if err != nil {
			return syncResult{}, err
		}
		delete(byName, item.Name)
	}
	// What is left in byName is every task the snapshot no longer names.
	if err := a.trash(ctx, byName); err != nil {
		return syncResult{}, err
	}
	if err := a.recordCatalog(ctx, runner, snap); err != nil {
		return syncResult{}, err
	}
	return a.res, nil
}

// existingByName indexes the runner's tasks (trashed ones included) by name,
// minus the ones the snapshot left out.
func (a *syncApply) existingByName(ctx context.Context, leftOut map[string]bool) (map[string]domain.Task, error) {
	existing, err := a.tx.ListTasksByRunnerID(ctx, a.runnerID)
	if err != nil {
		return nil, fmt.Errorf("list runner tasks: %w", err)
	}
	byName := make(map[string]domain.Task, len(existing))
	for _, t := range existing {
		if !leftOut[t.Name] {
			byName[t.Name] = t
		}
	}
	return byName, nil
}

// checkTaskCap refuses a sync that would take the org past maxOrgTasks. Every
// name a sync drops goes to the trash for 7 days, so a daemon cycling fresh
// names would otherwise pile up rows without end.
func (a *syncApply) checkTaskCap(ctx context.Context, items []SyncTaskInput, byName map[string]domain.Task) error {
	added := 0
	for _, item := range items {
		if _, found := byName[item.Name]; !found {
			added++
		}
	}
	if added == 0 {
		return nil
	}
	n, err := a.tx.CountTasks(ctx)
	if err != nil {
		return fmt.Errorf("count tasks: %w", err)
	}
	if int(n)+added > maxOrgTasks {
		return fmt.Errorf("%w: the organization would hold %d tasks, trashed ones included (at most %d)", ErrInvalid, int(n)+added, maxOrgTasks)
	}
	return nil
}

// update overlays item onto the existing task prev (matched by name or as a
// rename) and reconciles its schedules.
func (a *syncApply) update(ctx context.Context, item SyncTaskInput, prev domain.Task) error {
	adopts := prev.Sync == nil // a Station task the TOML takes over
	var before TaskWithChildren
	if adopts {
		var err error
		if before, err = loadChildren(ctx, a.tx, prev); err != nil {
			return err
		}
	}
	task := buildSyncedTask(item, prev, a.runnerID, a.syncID, a.now, true)
	// A station-declared service a runwisp.toml one of its name
	// adopts is the daemon's by name from now on.
	if adopts && prev.Kind.IsService() {
		a.res.adopted = append(a.res.adopted, prev.ID)
	}
	if prev.Name != item.Name {
		a.res.renamed = append(a.res.renamed, renameEvent{task: task, from: prev.Name})
	}
	updated := prev
	// A daemon re-sends its whole snapshot on every reconnect: write
	// (and count) only the tasks the snapshot actually changed.
	changed := syncChanged(task, prev)
	if changed {
		var err error
		updated, err = a.tx.UpdateTask(ctx, task)
		if err != nil {
			return fmt.Errorf("update task %q: %w", item.Name, err)
		}
		moved, err := shortenJitter(ctx, a.tx, prev, updated, a.now)
		if err != nil {
			return fmt.Errorf("update task %q: %w", item.Name, err)
		}
		a.res.firesMoved = a.res.firesMoved || moved
	}
	schedulesChange := false
	// When schedules are pinned, the operator's cron set is
	// authoritative: keep it and skip overlaying the TOML schedules.
	if !hasOverride(updated, overrideSchedules) {
		ev, err := reconcileSchedules(ctx, a.tx, updated.ID, item.Schedules, a.now)
		if err != nil {
			return err
		}
		if ev.changed {
			a.res.schedules = append(a.res.schedules, ev)
			changed, schedulesChange = true, true
		}
	}
	// The history otherwise leaves the TOML's own changes to the file, but
	// this one replaces what was only in Station.
	if adopts {
		after, err := loadChildren(ctx, a.tx, updated)
		if err != nil {
			return err
		}
		change := newTaskChange(domain.TaskChangeAdopt, a.now)
		if err := recordChange(ctx, a.tx, change, before, after, changedFields(prev, updated, schedulesChange, false), nil); err != nil {
			return err
		}
	}
	if changed {
		a.res.summary.Updated++
	}
	return nil
}

// insert creates a task the runner has not synced before, with its schedules.
func (a *syncApply) insert(ctx context.Context, item SyncTaskInput) error {
	task := buildSyncedTask(item, domain.Task{}, a.runnerID, a.syncID, a.now, false)
	inserted, err := a.tx.InsertTask(ctx, task)
	if err != nil {
		return fmt.Errorf("insert task %q: %w", item.Name, err)
	}
	a.res.summary.Added++
	schedules, err := insertSchedules(ctx, a.tx, inserted.ID, item.Schedules, true, a.now)
	if err != nil {
		return err
	}
	if len(schedules) > 0 {
		a.res.schedules = append(a.res.schedules, scheduleEvent{taskID: inserted.ID, hasNow: true, changed: true})
	}
	return nil
}

// trash moves the TOML tasks the snapshot no longer names to the trash.
// Station-authored tasks (Sync == nil) have no TOML counterpart, so a
// snapshot that omits them is not evidence of removal: only TOML tasks
// (Sync != nil) go to the trash, once.
func (a *syncApply) trash(ctx context.Context, dropped map[string]domain.Task) error {
	for _, t := range dropped {
		if t.Sync == nil || t.Trashed() {
			continue
		}
		t.DeletedAt = &a.now
		t.Sync = a.syncID
		t.UpdatedAt = a.now
		if _, err := a.tx.UpdateTask(ctx, t); err != nil {
			return fmt.Errorf("trash task %q: %w", t.Name, err)
		}
		a.res.summary.MarkedOutOfSync++
	}
	return nil
}

// recordCatalog mirrors the snapshot's task names onto the runner row
// (snapshot order preserved) so GET /runners returns task_names and the
// dashboard's config-reference dropdown populates, and records the catalog
// hash.
func (a *syncApply) recordCatalog(ctx context.Context, runner domain.Runner, snap syncSnapshot) error {
	runner.TaskNames = make([]string, 0, len(snap.tasks))
	for _, item := range snap.tasks {
		runner.TaskNames = append(runner.TaskNames, item.Name)
	}
	runner.UpdatedAt = a.now
	if _, err := a.tx.UpdateRunner(ctx, runner); err != nil {
		return fmt.Errorf("update runner task_names: %w", err)
	}
	// The sync id is the catalog's hash: a reconnect naming it skips
	// the next sync (TasksHashKnown). A catalog with tasks left out is
	// not recorded: recorded, it would keep them out even after an
	// upgrade taught the station to take them.
	hash := knownTasksHash(snap.syncID)
	if len(snap.leftOut) > 0 {
		hash = ""
	}
	if err := a.tx.SetRunnerTasksHash(ctx, a.runnerID, hash); err != nil {
		return fmt.Errorf("record tasks hash: %w", err)
	}
	return nil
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
