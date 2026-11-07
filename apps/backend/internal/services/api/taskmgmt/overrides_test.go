package taskmgmt

import (
	"context"
	"encoding/json"
	"reflect"
	"sort"
	"testing"

	"github.com/runwisp/station-backend/internal/domain"
)

// syncOne is a one-task snapshot helper: pushes a single TOML task/service for
// the runner and returns the reconciled row.
func syncOne(t *testing.T, svc *Service, orgID, runnerID, syncID string, item SyncTaskInput) domain.Task {
	t.Helper()
	if _, err := svc.SyncRunnerTasks(context.Background(), orgID, runnerID, SyncRunnerTasksInput{
		SyncID: syncID,
		Tasks:  []SyncTaskInput{item},
	}); err != nil {
		t.Fatalf("sync %q: %v", syncID, err)
	}
	got, err := svc.GetTask(context.Background(), orgID, mustTaskID(t, svc, orgID, runnerID, item.Name))
	if err != nil {
		t.Fatalf("get synced task: %v", err)
	}
	return got.Task
}

func mustTaskID(t *testing.T, svc *Service, orgID, runnerID, name string) string {
	t.Helper()
	page, err := svc.ListTaskPage(context.Background(), orgID, domain.TaskListFilter{Limit: 200})
	if err != nil {
		t.Fatalf("list tasks: %v", err)
	}
	for _, ta := range page.Tasks {
		if ta.RunnerID == runnerID && ta.Name == name {
			return ta.ID
		}
	}
	t.Fatalf("task %q not found", name)
	return ""
}

// TestUpdateTaskRecordsOverridesOnSyncedTask asserts that editing a TOML-synced
// task (Sync != nil) records each patched field's canonical key in
// OverriddenFields, so a later sync keeps the operator's value.
func TestUpdateTaskRecordsOverridesOnSyncedTask(t *testing.T) {
	svc, repo, _ := newService()
	seedRunner(t, repo, "org-1", "runner-a")

	synced := syncOne(t, svc, "org-1", "runner-a", "v1", SyncTaskInput{
		Name: "job", Group: "g1", Timeout: new(10),
	})

	timeout := 99
	group := "operator-group"
	updated, err := svc.UpdateTask(context.Background(), "org-1", synced.ID, UpdateTaskInput{
		Timeout: &timeout,
		Group:   &group,
	})
	if err != nil {
		t.Fatalf("UpdateTask: %v", err)
	}

	got := append([]string(nil), updated.Task.OverriddenFields...)
	sort.Strings(got)
	want := []string{overrideGroup, overrideTimeout}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("OverriddenFields = %v, want %v", got, want)
	}
}

// TestUpdateTaskUnchangedFieldsAreNotOverrides: the dashboard PATCHes the whole
// form on save, so a field sent with its current value must not pin it against
// later runwisp.toml changes. Clear resets a field and counts as an edit.
func TestUpdateTaskUnchangedFieldsAreNotOverrides(t *testing.T) {
	svc, repo, _ := newService()
	seedRunner(t, repo, "org-1", "runner-a")

	synced := syncOne(t, svc, "org-1", "runner-a", "v1", SyncTaskInput{
		Name: "job", Group: "g1", Timeout: new(10),
	})

	group, timeout, script := synced.Group, 10, json.RawMessage(" "+string(synced.Script))
	env := map[string]string{}
	updated, err := svc.UpdateTask(context.Background(), "org-1", synced.ID, UpdateTaskInput{
		Group: &group, Timeout: &timeout, Script: &script, Env: &env,
		Distribution: &synced.Distribution, Enabled: &synced.Enabled,
	})
	if err != nil {
		t.Fatalf("UpdateTask: %v", err)
	}
	if len(updated.Task.OverriddenFields) != 0 {
		t.Fatalf("unchanged save recorded overrides: %v", updated.Task.OverriddenFields)
	}

	updated, err = svc.UpdateTask(context.Background(), "org-1", synced.ID, UpdateTaskInput{
		Timeout: &timeout, Clear: []string{"timeout", "retentionRuns"},
	})
	if err != nil {
		t.Fatalf("UpdateTask clear: %v", err)
	}
	if updated.Task.Timeout != nil {
		t.Fatalf("Timeout = %v, want cleared", *updated.Task.Timeout)
	}
	if want := []string{overrideTimeout}; !reflect.DeepEqual(updated.Task.OverriddenFields, want) {
		t.Fatalf("OverriddenFields = %v, want %v", updated.Task.OverriddenFields, want)
	}
}

// TestUpdateTaskNoOverridesOnStationAuthoredTask asserts a station-authored task
// (Sync == nil) never accrues override markers: it has no TOML to diverge from.
func TestUpdateTaskNoOverridesOnStationAuthoredTask(t *testing.T) {
	svc, repo, _ := newService()
	seedRunner(t, repo, "org-1", "runner-a")

	created, err := svc.CreateTask(context.Background(), "org-1", CreateTaskInput{
		RunnerID: "runner-a", Name: "station-job", Kind: domain.KindTask,
	})
	if err != nil {
		t.Fatalf("CreateTask: %v", err)
	}
	timeout := 42
	updated, err := svc.UpdateTask(context.Background(), "org-1", created.Task.ID, UpdateTaskInput{
		Timeout: &timeout,
	})
	if err != nil {
		t.Fatalf("UpdateTask: %v", err)
	}
	if len(updated.Task.OverriddenFields) != 0 {
		t.Fatalf("station-authored task accrued overrides: %v", updated.Task.OverriddenFields)
	}
}

// TestSyncKeepsOverriddenFieldOverlaysRest is the headline guarantee: a synced
// field the operator edited stays sticky across re-sync, while every other field
// still tracks the daemon's TOML.
func TestSyncKeepsOverriddenFieldOverlaysRest(t *testing.T) {
	svc, repo, _ := newService()
	seedRunner(t, repo, "org-1", "runner-a")

	synced := syncOne(t, svc, "org-1", "runner-a", "v1", SyncTaskInput{
		Name: "job", Group: "g1", Timeout: new(10),
	})

	timeout := 99
	if _, err := svc.UpdateTask(context.Background(), "org-1", synced.ID, UpdateTaskInput{
		Timeout: &timeout,
	}); err != nil {
		t.Fatalf("UpdateTask: %v", err)
	}

	// Re-sync with new TOML values for both the overridden field and a free one.
	after := syncOne(t, svc, "org-1", "runner-a", "v2", SyncTaskInput{
		Name: "job", Group: "g2", Timeout: new(20),
	})

	if after.Timeout == nil || *after.Timeout != 99 {
		t.Errorf("overridden timeout = %v, want sticky 99", after.Timeout)
	}
	if after.Group != "g2" {
		t.Errorf("non-overridden group = %q, want re-overlaid g2", after.Group)
	}
}

// TestClearTaskOverridesRevertsField asserts clearing a marker lets the next
// sync re-overlay that field from TOML, and an empty list reverts everything.
func TestClearTaskOverridesRevertsField(t *testing.T) {
	svc, repo, _ := newService()
	seedRunner(t, repo, "org-1", "runner-a")

