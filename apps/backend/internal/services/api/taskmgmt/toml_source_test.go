package taskmgmt

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"testing"

	"github.com/runwisp/station-backend/internal/domain"
)

var shellScript = json.RawMessage(`{"type":"shell","command":"echo hi"}`)

func syncAll(t *testing.T, svc *Service, syncID string, items ...SyncTaskInput) {
	t.Helper()
	if _, err := svc.SyncRunnerTasks(context.Background(), "org-1", "runner-a", SyncRunnerTasksInput{SyncID: syncID, Tasks: items}); err != nil {
		t.Fatalf("sync %q: %v", syncID, err)
	}
}

func runnerTasks(t *testing.T, repo *fakeRepoFor) map[string]domain.Task {
	t.Helper()
	store, _, _ := repo.Open(context.Background(), "org-1")
	tasks, err := store.(*fakeRepo).ListTasksByRunnerID(context.Background(), "runner-a")
	if err != nil {
		t.Fatal(err)
	}
	out := make(map[string]domain.Task, len(tasks))
	for _, ta := range tasks {
		out[ta.Name] = ta
	}
	return out
}

// A whole-form save that changes nothing pins nothing; a changed field is
// pinned, and setting it back to the TOML value un-pins it.
func TestUpdateTaskPinsByValue(t *testing.T) {
	svc, repo, _ := newService()
	seedRunner(t, repo, "org-1", "runner-a")
	synced := syncOne(t, svc, "org-1", "runner-a", "v1", SyncTaskInput{
		Name: "job", Group: "g1", Timeout: new(10), Script: shellScript,
		Schedules: []ScheduleInput{{Cron: "0 * * * *"}},
	})

	group, timeout, enabled := "g1", 10, true
	script := json.RawMessage(`{ "taskName": "job", "type": "config" }`)
	env := map[string]string{}
	schedules := []ScheduleInput{{Cron: "0 * * * *", Timezone: "UTC"}}
	dist := domain.DistributionLoadBalanced
	same := UpdateTaskInput{
		Group: &group, Timeout: &timeout, Enabled: &enabled, Script: &script,
		Env: &env, Schedules: &schedules, Distribution: &dist,
	}
	got, err := svc.UpdateTask(context.Background(), "org-1", synced.ID, same)
	if err != nil {
		t.Fatalf("UpdateTask: %v", err)
	}
	if len(got.Task.OverriddenFields) != 0 {
		t.Fatalf("untouched save pinned %v", got.Task.OverriddenFields)
	}

	changed := 99
	same.Timeout = &changed
	if got, err = svc.UpdateTask(context.Background(), "org-1", synced.ID, same); err != nil {
		t.Fatalf("UpdateTask: %v", err)
	}
	if want := []string{overrideTimeout}; !reflect.DeepEqual(got.Task.OverriddenFields, want) {
		t.Fatalf("OverriddenFields = %v, want %v", got.Task.OverriddenFields, want)
	}

	same.Timeout = &timeout
	if got, err = svc.UpdateTask(context.Background(), "org-1", synced.ID, same); err != nil {
		t.Fatalf("UpdateTask: %v", err)
	}
	if len(got.Task.OverriddenFields) != 0 {
		t.Fatalf("back to the TOML value, still pinned %v", got.Task.OverriddenFields)
	}
}

// Resetting an override restores the TOML value at once, without a sync.
func TestClearTaskOverridesResetsImmediately(t *testing.T) {
	svc, repo, _ := newService()
	seedRunner(t, repo, "org-1", "runner-a")
	synced := syncOne(t, svc, "org-1", "runner-a", "v1", SyncTaskInput{
		Name: "job", Timeout: new(10), Schedules: []ScheduleInput{{Cron: "0 * * * *"}},
	})
	timeout := 99
	schedules := []ScheduleInput{{Cron: "*/5 * * * *"}}
	if _, err := svc.UpdateTask(context.Background(), "org-1", synced.ID, UpdateTaskInput{Timeout: &timeout, Schedules: &schedules}); err != nil {
		t.Fatalf("UpdateTask: %v", err)
	}

	got, err := svc.ClearTaskOverrides(context.Background(), "org-1", synced.ID, nil)
	if err != nil {
		t.Fatalf("ClearTaskOverrides: %v", err)
	}
	if got.Task.Timeout == nil || *got.Task.Timeout != 10 {
		t.Errorf("timeout = %v, want the TOML 10", got.Task.Timeout)
	}
	if len(got.Schedules) != 1 || got.Schedules[0].Cron != "0 * * * *" {
		t.Errorf("schedules = %+v, want the TOML one", got.Schedules)
	}
	if len(got.Task.OverriddenFields) != 0 {
		t.Errorf("OverriddenFields = %v, want none", got.Task.OverriddenFields)
	}
}

// A task renamed in the TOML keeps its ID when its script is unchanged.
func TestSyncMatchesRenameByScript(t *testing.T) {
	svc, repo, _ := newService()
	seedRunner(t, repo, "org-1", "runner-a")
	syncAll(t, svc, "v1", SyncTaskInput{Name: "old", Script: shellScript}, SyncTaskInput{Name: "other"})
	id := runnerTasks(t, repo)["old"].ID

