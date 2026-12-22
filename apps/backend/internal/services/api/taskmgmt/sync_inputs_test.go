package taskmgmt

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/msg"
	"github.com/runwisp/station-backend/internal/testutil/pubrec"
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
	created, err := createOne(svc, ctx, "org-1", CreateTaskInput{
		RunnerIDs: []string{"runner-a"},
		Name:      "backup",
		Kind:      domain.KindTask,
		Failures:  []string{"failed", "timeout"},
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

// TestSyncRunnerTasksKeepsUnchangedSchedules: the daemon re-sends every task
// on each reconnect. An unchanged schedule set must keep its rows (same ids,
// so executions stay linked and next_run_at is not re-seeded) and emit nothing.
func TestSyncRunnerTasksKeepsUnchangedSchedules(t *testing.T) {
	svc, repo, pub := newService()
	seedRunner(t, repo, "org-1", "runner-a")
	ctx := context.Background()
	in := SyncRunnerTasksInput{SyncID: "v1", Tasks: []SyncTaskInput{{
		Name:      "task",
		Schedules: []ScheduleInput{{Cron: "0 * * * *", Timezone: "UTC"}, {Cron: "30 * * * *"}},
	}}}
	scheduleIDs := func() map[string]bool {
		store, _, _ := repo.Open(ctx, "org-1")
		tasks, _ := store.(*fakeRepo).ListTasksByRunnerID(ctx, "runner-a")
		scheds, _ := store.(*fakeRepo).ListSchedulesByTaskID(ctx, tasks[0].ID)
		ids := map[string]bool{}
		for _, s := range scheds {
			ids[s.ID] = true
		}
		return ids
	}

	if _, err := svc.SyncRunnerTasks(ctx, "org-1", "runner-a", in); err != nil {
		t.Fatalf("initial sync: %v", err)
	}
	first := scheduleIDs()
	pub.Reset()

	in.SyncID = "v2"
	if _, err := svc.SyncRunnerTasks(ctx, "org-1", "runner-a", in); err != nil {
		t.Fatalf("re-sync: %v", err)
	}
	if got := scheduleIDs(); !reflect.DeepEqual(got, first) || len(got) != 2 {
		t.Fatalf("schedule ids = %v, want unchanged %v", got, first)
	}
	if got := pubrec.Topics[msg.ScheduleEvent](pub); len(got) != 0 {
		t.Fatalf("schedule events = %v, want none", got)
	}
	// Synced schedules are marked as coming from the runner's config.
	store, _, _ := repo.Open(ctx, "org-1")
	tasks, _ := store.(*fakeRepo).ListTasksByRunnerID(ctx, "runner-a")
	scheds, _ := store.(*fakeRepo).ListSchedulesByTaskID(ctx, tasks[0].ID)
	for _, sc := range scheds {
		if !sc.FromSDK {
			t.Errorf("synced schedule %s FromSDK = false", sc.Cron)
		}
	}
}

// Re-sending an unchanged snapshot (every reconnect) writes nothing; a real
// change still lands.
func TestSyncRunnerTasksSkipsUnchanged(t *testing.T) {
	svc, repo, _ := newService()
	seedRunner(t, repo, "org-1", "runner-a")
	sync := func(id, desc string) SyncSummary {
		t.Helper()
		got, err := svc.SyncRunnerTasks(context.Background(), "org-1", "runner-a", SyncRunnerTasksInput{
			SyncID: id,
			Tasks:  []SyncTaskInput{{Name: "task", Description: desc, Schedules: []ScheduleInput{{Cron: "0 * * * *", Timezone: "UTC"}}}},
		})
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	sync("v1", "a")
	if got := sync("v1", "a"); got.Updated != 0 {
		t.Fatalf("unchanged re-sync updated %d tasks", got.Updated)
	}
	if got := sync("v2", "b"); got.Updated != 1 {
		t.Fatalf("changed description updated %d tasks, want 1", got.Updated)
	}
}

// A compose service keeps the compose service the daemon reports, and loses
// it when the daemon stops reporting one.
func TestSyncRunnerTasksStoresComposeService(t *testing.T) {
	svc, repo, _ := newService()
	seedRunner(t, repo, "org-1", "runner-a")
	sync := func(id, composeService string) domain.Task {
		t.Helper()
		if _, err := svc.SyncRunnerTasks(context.Background(), "org-1", "runner-a", SyncRunnerTasksInput{
			SyncID: id,
			Tasks:  []SyncTaskInput{{Name: "orange.api", Kind: domain.KindService, ComposeService: composeService}},
		}); err != nil {
			t.Fatal(err)
		}
		store, _, _ := repo.Open(context.Background(), "org-1")
		got, err := store.(*fakeRepo).GetTaskByRunnerName(context.Background(), "runner-a", "orange.api")
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	if got := sync("v1", "api"); got.ComposeService != "api" {
		t.Fatalf("ComposeService = %q, want api", got.ComposeService)
	}
	if got := sync("v2", ""); got.ComposeService != "" {
		t.Fatalf("ComposeService = %q after the daemon dropped it", got.ComposeService)
	}
}

// A sync stores the catalog hash, so a reconnecting daemon whose catalog is
// unchanged is told the station already knows it and skips tasks:sync.
func TestTasksHashKnownAfterSync(t *testing.T) {
	svc, repo, _ := newService()
	seedRunner(t, repo, "org-1", "runner-a")
	ctx := context.Background()

	if known, err := svc.TasksHashKnown(ctx, "org-1", "runner-a", "h1"); err != nil || known {
		t.Fatalf("before sync: known=%v err=%v, want false", known, err)
	}
	if _, err := svc.SyncRunnerTasks(ctx, "org-1", "runner-a", SyncRunnerTasksInput{
		SyncID: "h1", Tasks: []SyncTaskInput{{Name: "a"}},
	}); err != nil {
		t.Fatalf("SyncRunnerTasks: %v", err)
	}
	for hash, want := range map[string]bool{"h1": true, "h2": false, "": false} {
		if known, err := svc.TasksHashKnown(ctx, "org-1", "runner-a", hash); err != nil || known != want {
			t.Errorf("hash %q: known=%v err=%v, want %v", hash, known, err, want)
		}
	}
}

// A catalog with a task left out is not recorded, so the daemon keeps sending
// it and the task arrives once the station can take it. A hash recorded by an
// older ingest version is not known either.
func TestTasksHashNotKnownWhenTasksLeftOutOrIngestChanged(t *testing.T) {
	svc, repo, _ := newService()
	seedRunner(t, repo, "org-1", "runner-a")
	ctx := context.Background()

	if _, err := svc.SyncRunnerTasks(ctx, "org-1", "runner-a", SyncRunnerTasksInput{
		SyncID: "h1", Tasks: []SyncTaskInput{{Name: "a"}, {Name: "b", Kind: "from-the-future"}},
	}); err != nil {
		t.Fatalf("SyncRunnerTasks: %v", err)
	}
	if known, err := svc.TasksHashKnown(ctx, "org-1", "runner-a", "h1"); err != nil || known {
		t.Fatalf("known=%v err=%v, want false with a task left out", known, err)
	}

	r, closeRepo, _ := repo.Open(ctx, "org-1")
	defer closeRepo()
	if err := r.SetRunnerTasksHash(ctx, "runner-a", "h1"); err != nil { // pre-version form
		t.Fatal(err)
	}
	if known, _ := svc.TasksHashKnown(ctx, "org-1", "runner-a", "h1"); known {
		t.Fatal("a hash recorded without the ingest version must not be known")
	}
}

// A daemon's sync can't fill the shared database: its id (stamped on every
// task it writes) is bounded, and so are a runner's task rows, trashed ones
// included, which fresh names each sync would otherwise pile up.
func TestSyncRunnerTasksBoundsStorage(t *testing.T) {
	ctx := context.Background()
	svc, repo, _ := newService()
	seedRunner(t, repo, "org-1", "runner-a")
	if _, err := svc.SyncRunnerTasks(ctx, "org-1", "runner-a", SyncRunnerTasksInput{
		SyncID: strings.Repeat("h", maxSyncIDBytes+1), Tasks: []SyncTaskInput{{Name: "a"}},
	}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("oversized sync id: err = %v, want ErrInvalid", err)
	}

	batch := func(round, n int) []SyncTaskInput {
		tasks := make([]SyncTaskInput, n)
		for i := range tasks {
			tasks[i] = SyncTaskInput{Name: fmt.Sprintf("r%d-%d", round, i)}
		}
		return tasks
	}
	half := maxOrgTasks / 2
	for round := range 2 {
		if _, err := svc.SyncRunnerTasks(ctx, "org-1", "runner-a", SyncRunnerTasksInput{SyncID: fmt.Sprint(round), Tasks: batch(round, half)}); err != nil {
			t.Fatalf("round %d: %v", round, err)
		}
	}
	if _, err := svc.SyncRunnerTasks(ctx, "org-1", "runner-a", SyncRunnerTasksInput{SyncID: "2", Tasks: batch(2, 1)}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("sync past the runner's task rows: err = %v, want ErrInvalid", err)
	}
	// Re-sending what the runner already has still works.
	if _, err := svc.SyncRunnerTasks(ctx, "org-1", "runner-a", SyncRunnerTasksInput{SyncID: "1", Tasks: batch(1, half)}); err != nil {
		t.Fatalf("unchanged catalog: %v", err)
	}
}

// manual_trigger = false is stored from the sync and locks the service:
// Station refuses to control it, since its daemon would. A later sync that
// drops the flag unlocks it.
func TestSyncRunnerTasksManualTrigger(t *testing.T) {
	svc, repo, _ := newService()
	seedRunner(t, repo, "org-1", "runner-a")
	ctx := context.Background()
	sync := func(id string, manual *bool) domain.Task {
		t.Helper()
		if _, err := svc.SyncRunnerTasks(ctx, "org-1", "runner-a", SyncRunnerTasksInput{
			SyncID: id,
			Tasks:  []SyncTaskInput{{Name: "web", Kind: domain.KindService, ManualTrigger: manual}},
		}); err != nil {
			t.Fatal(err)
		}
		store, _, _ := repo.Open(ctx, "org-1")
		got, err := store.(*fakeRepo).GetTaskByRunnerName(ctx, "runner-a", "web")
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	off := false
	task := sync("v1", &off)
	if !task.NoManualTrigger {
		t.Fatal("manualTrigger false not stored")
	}
	if _, err := svc.ControlService(ctx, "org-1", task.ID, "start"); !errors.Is(err, core.ErrManualTriggerOff) {
		t.Fatalf("ControlService err = %v, want ErrManualTriggerOff", err)
	}
	if task = sync("v2", nil); task.NoManualTrigger {
		t.Fatal("absent manualTrigger kept the task locked")
	}
}
