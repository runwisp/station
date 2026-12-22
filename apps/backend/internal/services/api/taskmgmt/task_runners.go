package taskmgmt

import (
	"context"
	"fmt"
	"reflect"
	"slices"
	"sort"
	"strings"

	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/domain"
)

// GetTaskRunners returns one task on every runner it is on: the copies of
// taskID's name, taskID first, then the others by runner. A trashed task
// returns only itself, as its name may live on elsewhere as another task.
// Each copy carries its schedules, triggers, next run and last run, as
// GetTask's does.
func (s *Service) GetTaskRunners(ctx context.Context, orgID, taskID string) ([]TaskWithChildren, error) {
	out, err := core.Query(ctx, s.repo, orgID, func(repo Repo) ([]TaskWithChildren, error) {
		anchor, err := requireTask(ctx, repo, taskID)
		if err != nil {
			return nil, err
		}
		tasks := []domain.Task{anchor}
		if !anchor.Trashed() {
			copies, err := repo.ListTasksByName(ctx, anchor.Name)
			if err != nil {
				return nil, err
			}
			for _, t := range copies {
				if t.ID != anchor.ID {
					tasks = append(tasks, t)
				}
			}
		}
		return withChildren(ctx, repo, tasks)
	})
	if err != nil {
		return nil, fmt.Errorf("taskmgmt: task runners: %w", err)
	}
	return out, nil
}

// withChildren loads each task's schedules, triggers (with their targets'
// names), next run and last run.
func withChildren(ctx context.Context, repo Repo, tasks []domain.Task) ([]TaskWithChildren, error) {
	ids := make([]string, len(tasks))
	for i, t := range tasks {
		ids[i] = t.ID
	}
	nr, err := repo.NextRunByTask(ctx, ids)
	if err != nil {
		return nil, err
	}
	lr, err := repo.LatestExecByTask(ctx, ids)
	if err != nil {
		return nil, err
	}
	out := make([]TaskWithChildren, len(tasks))
	var targets []string
	for i, t := range tasks {
		c := TaskWithChildren{Task: t}
		if c.Schedules, err = repo.ListSchedulesByTaskID(ctx, t.ID); err != nil {
			return nil, err
		}
		if c.Triggers, err = repo.ListTaskTriggersBySource(ctx, t.ID); err != nil {
			return nil, err
		}
		for _, tr := range c.Triggers {
			targets = append(targets, tr.TargetTaskID)
		}
		if v, ok := nr[t.ID]; ok {
			c.NextRun = &v
		}
		if v, ok := lr[t.ID]; ok {
			c.LastRun = &v
		}
		out[i] = c
	}
	names, err := repo.TaskRefsByID(ctx, targets)
	if err != nil {
		return nil, err
	}
	for i := range out {
		out[i].TargetNames = names
	}
	return out, nil
}

// Differs lists the fields, keyed like the override keys, whose value is not
// the same on every copy. The script is compared as it runs (a runwisp.toml
// config reference by its resolved form); schedules and triggers as sets,
// a trigger by its condition and target's name.
func Differs(copies []TaskWithChildren) []string {
	if len(copies) < 2 {
		return []string{}
	}
	set := map[string]struct{}{}
	first := copies[0]
	for _, c := range copies[1:] {
		for _, key := range differingFields(first.Task, c.Task) {
			if key != overrideScript {
				set[key] = struct{}{}
			}
		}
		for key, get := range copyFields {
			if !reflect.DeepEqual(get(first.Task), get(c.Task)) {
				set[key] = struct{}{}
			}
		}
		if !sameScheduleSet(schedulesAsInput(first.Schedules), schedulesAsInput(c.Schedules)) {
			set[overrideSchedules] = struct{}{}
		}
		if !slices.Equal(triggerSet(first), triggerSet(c)) {
			set["triggers"] = struct{}{}
		}
	}
	out := make([]string, 0, len(set))
	for k := range set {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// copyFields are the fields beyond the override keys that copies of a task
// can differ in, keyed like the task's JSON fields.
var copyFields = map[string]func(domain.Task) any{
	overrideScript:      func(t domain.Task) any { return jsonValue(effectiveScript(t)) },
	"kind":              func(t domain.Task) any { return t.Kind },
	"logStorage":        func(t domain.Task) any { return t.LogStorage },
	"retentionRuns":     func(t domain.Task) any { return t.RetentionRuns },
	"retentionInterval": func(t domain.Task) any { return t.RetentionInterval },
}

// effectiveScript is the script t runs: for a runwisp.toml task that doesn't
// override it, the daemon's resolved form of its config reference.
func effectiveScript(t domain.Task) []byte {
	if t.Sync != nil && !hasOverride(t, overrideScript) && len(t.ResolvedScript) > 0 {
		return t.ResolvedScript
	}
	return t.Script
}

// triggerSet is c's triggers as sorted "condition target-name" strings; the
// target's runner is left out, as each copy triggers its own runner's task.
func triggerSet(c TaskWithChildren) []string {
	out := make([]string, len(c.Triggers))
	for i, tr := range c.Triggers {
		name := c.TargetNames[tr.TargetTaskID]
		if _, after, ok := strings.Cut(name, "/"); ok {
			name = after
		}
		out[i] = string(tr.Condition) + " " + name
	}
	sort.Strings(out)
	return out
}
