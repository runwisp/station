package taskmgmt

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/runwisp/station-backend/internal/domain"
)

func TestSyncRunnerTasksDefaultsEnumFields(t *testing.T) {
	svc, repo, _ := newService()
	seedRunner(t, repo, "org-1", "runner-a")

	if _, err := svc.SyncRunnerTasks(context.Background(), "org-1", "runner-a", SyncRunnerTasksInput{
		SyncID: "s1",
		Tasks:  []SyncTaskInput{{Name: "t"}},
	}); err != nil {
		t.Fatalf("sync: %v", err)
	}

	store, _, _ := repo.Open(context.Background(), "org-1")
	tasks, _ := store.(*fakeRepo).ListTasksByRunnerID(context.Background(), "runner-a")
	if len(tasks) != 1 {
		t.Fatalf("tasks = %d", len(tasks))
	}
	if tasks[0].Distribution != domain.DistributionLoadBalanced {
		t.Fatalf("distribution = %q", tasks[0].Distribution)
	}
	if tasks[0].ConcurrencyBehavior != domain.ConcurrencyBehaviorQueue {
		t.Fatalf("concurrencyBehavior = %q", tasks[0].ConcurrencyBehavior)
	}
	if tasks[0].RestartPolicy != domain.RestartNever {
		t.Fatalf("restartPolicy = %q", tasks[0].RestartPolicy)
	}
	if !tasks[0].Enabled {
		t.Fatalf("enabled should default to true")
	}
}

// The daemon syncs on_overlap = "kill" verbatim; it must land as terminate
// instead of failing the runner's whole sync.
func TestSyncRunnerTasksMapsKillToTerminate(t *testing.T) {
	svc, repo, _ := newService()
	seedRunner(t, repo, "org-1", "runner-a")

	if _, err := svc.SyncRunnerTasks(context.Background(), "org-1", "runner-a", SyncRunnerTasksInput{
		SyncID: "s1",
		Tasks:  []SyncTaskInput{{Name: "t", ConcurrencyBehavior: "kill"}},
	}); err != nil {
		t.Fatalf("sync: %v", err)
	}
	store, _, _ := repo.Open(context.Background(), "org-1")
	tasks, _ := store.(*fakeRepo).ListTasksByRunnerID(context.Background(), "runner-a")
	if len(tasks) != 1 || tasks[0].ConcurrencyBehavior != domain.ConcurrencyBehaviorTerminate {
		t.Fatalf("tasks = %+v, want one task with terminate", tasks)
	}
}

func TestSyncRunnerTasksStoresInputDefinitionAndValues(t *testing.T) {
	svc, repo, _ := newService()
	seedRunner(t, repo, "org-1", "runner-a")

	if _, err := svc.SyncRunnerTasks(context.Background(), "org-1", "runner-a", SyncRunnerTasksInput{
		SyncID: "s1",
		Tasks: []SyncTaskInput{{
			Name:            "backup",
			InputDefinition: domain.InputDefinition{"target": {Kind: domain.TaskParamArg, Required: true}},
			InputValues:     domain.InputValues{"target": "sftp://backup"},
		}},
	}); err != nil {
		t.Fatalf("sync: %v", err)
	}

	store, _, _ := repo.Open(context.Background(), "org-1")
	tasks, _ := store.(*fakeRepo).ListTasksByRunnerID(context.Background(), "runner-a")
	if len(tasks) != 1 {
		t.Fatalf("tasks = %d, want 1", len(tasks))
	}
	p, ok := tasks[0].InputDefinition["target"]
	if !ok || p.Kind != domain.TaskParamArg || !p.Required {
		t.Fatalf("InputDefinition[target] = %+v, ok=%v", p, ok)
	}
	if tasks[0].InputValues["target"] != "sftp://backup" {
		t.Fatalf("InputValues[target] = %q, want sftp://backup", tasks[0].InputValues["target"])
	}
}

// TestSyncRunnerTasksRespectsInputDefinitionOverride asserts that once an
// operator edits inputDefinition/inputValues station-side, a later sync keeps
// the operator's values instead of overlaying the daemon's TOML snapshot:
// the same sticky-override behavior every other synced field gets (see
// TestUpdateTaskRecordsOverridesOnSyncedTask).
func TestSyncRunnerTasksRespectsInputDefinitionOverride(t *testing.T) {
	svc, repo, _ := newService()
	seedRunner(t, repo, "org-1", "runner-a")

	synced := syncOne(t, svc, "org-1", "runner-a", "v1", SyncTaskInput{
		Name:            "backup",
		InputDefinition: domain.InputDefinition{"target": {Kind: domain.TaskParamArg}},
		InputValues:     domain.InputValues{"target": "toml-default"},
	})

	operatorValues := domain.InputValues{"target": "operator-value"}
	if _, err := svc.UpdateTask(context.Background(), "org-1", synced.ID, UpdateTaskInput{
		InputValues: &operatorValues,
	}); err != nil {
		t.Fatalf("UpdateTask: %v", err)
	}

	if _, err := svc.SyncRunnerTasks(context.Background(), "org-1", "runner-a", SyncRunnerTasksInput{
		SyncID: "v2",
		Tasks: []SyncTaskInput{{
			Name:            "backup",
			InputDefinition: domain.InputDefinition{"target": {Kind: domain.TaskParamArg}},
			InputValues:     domain.InputValues{"target": "toml-default-changed"},
		}},
	}); err != nil {
		t.Fatalf("second sync: %v", err)
	}

	got, err := svc.GetTask(context.Background(), "org-1", synced.ID)
	if err != nil {
		t.Fatalf("GetTask: %v", err)
	}
	if got.Task.InputValues["target"] != "operator-value" {
		t.Fatalf("InputValues[target] = %q, want operator-value to stick", got.Task.InputValues["target"])
	}
}

// A Station task adopted by a same-named TOML task drops its Station-side
// failures list: the runner's runwisp.toml classifies it from then on. A list
// set afterwards is an override and survives the next sync.
func TestSyncRunnerTasksAdoptionClearsFailures(t *testing.T) {
	svc, repo, _ := newService()
	seedRunner(t, repo, "org-1", "runner-a")
	ctx := context.Background()
	created, err := svc.CreateTask(ctx, "org-1", CreateTaskInput{
		RunnerID: "runner-a",
		Name:     "backup",
		Kind:     domain.KindTask,
		Failures: []string{"failed", "timeout"},
	})
	if err != nil {
		t.Fatalf("CreateTask: %v", err)
	}
	if _, err := svc.SyncRunnerTasks(ctx, "org-1", "runner-a", SyncRunnerTasksInput{
		SyncID: "v1",
		Tasks:  []SyncTaskInput{{Name: "backup"}},
	}); err != nil {
		t.Fatalf("SyncRunnerTasks: %v", err)
	}
	store, _, _ := repo.Open(ctx, "org-1")
	got, err := store.(*fakeRepo).GetTaskByID(ctx, created.Task.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Sync == nil || len(got.Failures) != 0 {
		t.Fatalf("adopted task: sync=%v failures=%v", got.Sync, got.Failures)
	}
	if _, err := svc.UpdateTask(ctx, "org-1", got.ID, UpdateTaskInput{Failures: &[]string{}}); err != nil {
		t.Fatalf("edit with an empty list must pass: %v", err)
	}
	updated, err := svc.UpdateTask(ctx, "org-1", got.ID, UpdateTaskInput{Failures: &[]string{"failed"}})
	if err != nil {
		t.Fatalf("override failures: %v", err)
	}
	if !updated.Task.HasOverride(overrideFailures) {
		t.Fatalf("OverriddenFields = %v, want failures pinned", updated.Task.OverriddenFields)
	}
	syncOne(t, svc, "org-1", "runner-a", "v2", SyncTaskInput{Name: "backup"})
	if got, _ = store.(*fakeRepo).GetTaskByID(ctx, got.ID); !reflect.DeepEqual(got.Failures, []string{"failed"}) {
		t.Fatalf("failures after re-sync = %v, want the override kept", got.Failures)
	}
}

