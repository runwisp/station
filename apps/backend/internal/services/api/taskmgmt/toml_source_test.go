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

	syncAll(t, svc, "v2", SyncTaskInput{Name: "new", Script: json.RawMessage(`{"command":"echo hi","type":"shell"}`)}, SyncTaskInput{Name: "other"})
	tasks := runnerTasks(t, repo)
	if len(tasks) != 2 || tasks["new"].ID != id || tasks["new"].Trashed() {
		t.Fatalf("tasks = %+v, want old renamed to new in place", tasks)
	}
}

// Two dropped tasks sharing the script are ambiguous: no rename, both trashed.
func TestSyncAmbiguousRenameTrashes(t *testing.T) {
	svc, repo, _ := newService()
	seedRunner(t, repo, "org-1", "runner-a")
	syncAll(t, svc, "v1", SyncTaskInput{Name: "a", Script: shellScript}, SyncTaskInput{Name: "b", Script: shellScript})
	syncAll(t, svc, "v2", SyncTaskInput{Name: "c", Script: shellScript})
	tasks := runnerTasks(t, repo)
	if len(tasks) != 3 || !tasks["a"].Trashed() || !tasks["b"].Trashed() || tasks["c"].Trashed() {
		t.Fatalf("tasks = %+v, want a and b trashed, c new", tasks)
	}
}

// A task the TOML drops goes to the trash and comes back, same ID, when the
// TOML declares it again, under its name or (a rename split across two
// syncs) under a new one with the same script.
func TestSyncRevivesTrashedTask(t *testing.T) {
	svc, repo, _ := newService()
	seedRunner(t, repo, "org-1", "runner-a")
	syncAll(t, svc, "v1", SyncTaskInput{Name: "a", Script: shellScript})
	id := runnerTasks(t, repo)["a"].ID

	syncAll(t, svc, "v2")
	if !runnerTasks(t, repo)["a"].Trashed() {
		t.Fatal("a not trashed")
	}
	syncAll(t, svc, "v3", SyncTaskInput{Name: "a", Script: shellScript})
	if a := runnerTasks(t, repo)["a"]; a.ID != id || a.Trashed() {
		t.Fatalf("a = %+v, want revived with ID %s", a, id)
	}

	syncAll(t, svc, "v4")
	syncAll(t, svc, "v5", SyncTaskInput{Name: "b", Script: shellScript})
	tasks := runnerTasks(t, repo)
	if len(tasks) != 1 || tasks["b"].ID != id || tasks["b"].Trashed() {
		t.Fatalf("tasks = %+v, want a revived as b", tasks)
	}
}

func TestTOMLTaskGuards(t *testing.T) {
	svc, repo, _ := newService()
	seedRunner(t, repo, "org-1", "runner-a")
	syncAll(t, svc, "v1", SyncTaskInput{Name: "a"})
	id := runnerTasks(t, repo)["a"].ID
	ctx := context.Background()

	if err := svc.DeleteTask(ctx, "org-1", id); !errors.Is(err, ErrTaskInSync) {
		t.Fatalf("DeleteTask = %v, want ErrTaskInSync", err)
	}
	name := "renamed"
	if _, err := svc.UpdateTask(ctx, "org-1", id, UpdateTaskInput{Name: &name}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("rename = %v, want ErrInvalid", err)
	}
	enabled := false
	if _, err := svc.UpdateTask(ctx, "org-1", id, UpdateTaskInput{Enabled: &enabled}); err != nil {
		t.Fatalf("disable: %v", err)
	}

	syncAll(t, svc, "v2")
	if _, err := svc.UpdateTask(ctx, "org-1", id, UpdateTaskInput{Enabled: &enabled}); !errors.Is(err, ErrTaskTrashed) {
		t.Fatalf("edit trashed = %v, want ErrTaskTrashed", err)
	}
	if _, err := createOne(svc, ctx, "org-1", CreateTaskInput{RunnerIDs: []string{"runner-a"}, Name: "a", Kind: domain.KindTask}); !errors.Is(err, ErrNameInTrash) {
		t.Fatalf("create over trashed name = %v, want ErrNameInTrash", err)
	}
	if err := svc.DeleteTask(ctx, "org-1", id); err != nil {
		t.Fatalf("delete trashed: %v", err)
	}
}

func TestStationTaskRejectsConfigScript(t *testing.T) {
	svc, repo, _ := newService()
	seedRunner(t, repo, "org-1", "runner-a")
	_, err := createOne(svc, context.Background(), "org-1", CreateTaskInput{
		RunnerIDs: []string{"runner-a"}, Name: "copy", Kind: domain.KindTask, Script: configScript("a"),
	})
	if !errors.Is(err, ErrInvalid) {
		t.Fatalf("CreateTask = %v, want ErrInvalid", err)
	}
}

// The config reference is internal: the API hides it and won't take one, so
// a TOML task's script override resets through ClearTaskOverrides.
func TestConfigScriptStaysInternal(t *testing.T) {
	svc, repo, _ := newService()
	seedRunner(t, repo, "org-1", "runner-a")
	synced := syncOne(t, svc, "org-1", "runner-a", "v1", SyncTaskInput{
		Name: "job", Script: json.RawMessage(`{"type":"shell","script":"echo toml"}`),
	})
	if got := StationScript(synced); got != nil {
		t.Fatalf("StationScript = %s, want nil for a task following its TOML", got)
	}
	custom := json.RawMessage(`{"type":"shell","script":"echo operator"}`)
	over, err := svc.UpdateTask(context.Background(), "org-1", synced.ID, UpdateTaskInput{Script: &custom})
	if err != nil {
		t.Fatalf("UpdateTask: %v", err)
	}
	if got := StationScript(over.Task); string(got) != string(custom) {
		t.Fatalf("StationScript = %s, want the override %s", got, custom)
	}
	ref := configScript("job")
	if _, err := svc.UpdateTask(context.Background(), "org-1", synced.ID, UpdateTaskInput{Script: &ref}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("UpdateTask with a config script = %v, want ErrInvalid", err)
	}
}

// TOMLValues lists the TOML value behind each override, for the dashboard.
func TestTOMLValues(t *testing.T) {
	svc, repo, _ := newService()
	seedRunner(t, repo, "org-1", "runner-a")
	synced := syncOne(t, svc, "org-1", "runner-a", "v1", SyncTaskInput{
		Name: "job", Timeout: new(10), Schedules: []ScheduleInput{{Cron: "0 * * * *"}},
	})
	timeout, failures := 99, []string{"+3"}
	schedules := []ScheduleInput{{Cron: "*/5 * * * *"}}
	got, err := svc.UpdateTask(context.Background(), "org-1", synced.ID, UpdateTaskInput{Timeout: &timeout, Schedules: &schedules, Failures: &failures})
	if err != nil {
		t.Fatalf("UpdateTask: %v", err)
	}
	vals := TOMLValues(got.Task)
	if v, ok := vals[overrideTimeout].(*int); !ok || *v != 10 {
		t.Errorf("timeout = %#v, want the TOML 10", vals[overrideTimeout])
	}
	if rows, ok := vals[overrideSchedules].([]map[string]any); !ok || len(rows) != 1 || rows[0]["cron"] != "0 * * * *" {
		t.Errorf("schedules = %#v, want the TOML one", vals[overrideSchedules])
	}
	if _, ok := vals[overrideFailures]; ok {
		t.Error("failures has no TOML value on the station and must not be listed")
	}
}

// failures: [] (nothing fails) is a value of its own, not the default: on a
// TOML task it pins an override the dispatch sends, and clear drops it again.
func TestFailuresEmptyPinsAndClearResets(t *testing.T) {
	svc, repo, _ := newService()
	seedRunner(t, repo, "org-1", "runner-a")
	synced := syncOne(t, svc, "org-1", "runner-a", "v1", SyncTaskInput{Name: "job"})
	none := []string{}
	got, err := svc.UpdateTask(context.Background(), "org-1", synced.ID, UpdateTaskInput{Failures: &none})
	if err != nil {
		t.Fatalf("UpdateTask: %v", err)
	}
	if !hasOverride(got.Task, overrideFailures) || got.Task.Failures == nil || got.Task.DaemonKnobs(nil, nil).Failures == nil {
		t.Fatalf("after []: overrides %v failures %#v, want a pinned, sent []", got.Task.OverriddenFields, got.Task.Failures)
	}
	got, err = svc.UpdateTask(context.Background(), "org-1", synced.ID, UpdateTaskInput{Clear: []string{"failures"}})
	if err != nil {
		t.Fatalf("UpdateTask clear: %v", err)
	}
	if hasOverride(got.Task, overrideFailures) || got.Task.Failures != nil {
		t.Fatalf("after clear: overrides %v failures %#v, want the default", got.Task.OverriddenFields, got.Task.Failures)
	}
}
