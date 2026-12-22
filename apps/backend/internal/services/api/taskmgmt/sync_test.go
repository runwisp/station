package taskmgmt

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"slices"
	"testing"

	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/msg"
	"github.com/runwisp/station-backend/internal/testutil/pubrec"
)

func TestSyncRunnerTasksAddsNewTasks(t *testing.T) {
	svc, repo, pub := newService()
	seedRunner(t, repo, "org-1", "runner-a")

	enabled := true
	got, err := svc.SyncRunnerTasks(context.Background(), "org-1", "runner-a", SyncRunnerTasksInput{
		SyncID: "sync-abc",
		Tasks: []SyncTaskInput{
			{
				Name:    "backup",
				Enabled: &enabled,
				Schedules: []ScheduleInput{
					{Cron: "*/5 * * * *", Timezone: "UTC"},
				},
			},
			{
				Name: "healthcheck",
			},
		},
	})
	if err != nil {
		t.Fatalf("SyncRunnerTasks: %v", err)
	}
	if got.Added != 2 || got.Updated != 0 || got.MarkedOutOfSync != 0 || got.Total != 2 {
		t.Fatalf("summary = %+v", got)
	}

	store, _, _ := repo.Open(context.Background(), "org-1")
	tasks, _ := store.(*fakeRepo).ListTasksByRunnerID(context.Background(), "runner-a")
	if len(tasks) != 2 {
		t.Fatalf("tasks = %d, want 2", len(tasks))
	}
	for _, ta := range tasks {
		if ta.Sync == nil || *ta.Sync != "sync-abc" {
			t.Fatalf("task %q sync = %v, want sync-abc", ta.Name, ta.Sync)
		}
		if ta.Trashed() {
			t.Fatalf("task %q trashed on add", ta.Name)
		}
	}

	if got := pubrec.Topics[msg.ScheduleEvent](pub); !slices.Equal(got, []string{msg.TopicScheduleUpsert("org-1")}) {
		t.Fatalf("schedule events = %v, want one %s", got, msg.TopicScheduleUpsert("org-1"))
	}
}

func TestSyncRunnerTasksUpdatesExisting(t *testing.T) {
	svc, repo, _ := newService()
	seedRunner(t, repo, "org-1", "runner-a")

	if _, err := svc.SyncRunnerTasks(context.Background(), "org-1", "runner-a", SyncRunnerTasksInput{
		SyncID: "v1",
		Tasks: []SyncTaskInput{{
			Name: "task",
			Schedules: []ScheduleInput{
				{Cron: "0 * * * *", Timezone: "UTC"},
			},
		}},
	}); err != nil {
		t.Fatalf("initial sync: %v", err)
	}

	got, err := svc.SyncRunnerTasks(context.Background(), "org-1", "runner-a", SyncRunnerTasksInput{
		SyncID: "v2",
		Tasks: []SyncTaskInput{{
			Name: "task",
			Schedules: []ScheduleInput{
				{Cron: "*/30 * * * *", Timezone: "UTC"},
			},
		}},
	})
	if err != nil {
		t.Fatalf("second sync: %v", err)
	}
	if got.Added != 0 || got.Updated != 1 || got.MarkedOutOfSync != 0 || got.Total != 1 {
		t.Fatalf("summary = %+v", got)
	}

	store, _, _ := repo.Open(context.Background(), "org-1")
	tasks, _ := store.(*fakeRepo).ListTasksByRunnerID(context.Background(), "runner-a")
	if len(tasks) != 1 {
		t.Fatalf("tasks = %d, want 1", len(tasks))
	}
	if tasks[0].Sync == nil {
		t.Fatal("sync marker cleared")
	}
	scheds, _ := store.(*fakeRepo).ListSchedulesByTaskID(context.Background(), tasks[0].ID)
	if len(scheds) != 1 || scheds[0].Cron != "*/30 * * * *" {
		t.Fatalf("schedules = %+v, want one with cron */30 * * * *", scheds)
	}
}

func TestSyncRunnerTasksTrashesMissing(t *testing.T) {
	svc, repo, _ := newService()
	seedRunner(t, repo, "org-1", "runner-a")

	if _, err := svc.SyncRunnerTasks(context.Background(), "org-1", "runner-a", SyncRunnerTasksInput{
		SyncID: "v1",
		Tasks:  []SyncTaskInput{{Name: "keep"}, {Name: "drop"}},
	}); err != nil {
		t.Fatalf("initial sync: %v", err)
	}

	got, err := svc.SyncRunnerTasks(context.Background(), "org-1", "runner-a", SyncRunnerTasksInput{
		SyncID: "v2",
		Tasks:  []SyncTaskInput{{Name: "keep"}},
	})
	if err != nil {
		t.Fatalf("second sync: %v", err)
	}
	if got.Added != 0 || got.Updated != 0 || got.MarkedOutOfSync != 1 || got.Total != 1 {
		t.Fatalf("summary = %+v", got)
	}

	store, _, _ := repo.Open(context.Background(), "org-1")
	tasks, _ := store.(*fakeRepo).ListTasksByRunnerID(context.Background(), "runner-a")
	if len(tasks) != 2 {
		t.Fatalf("tasks = %d, want 2 (drop is kept, in the trash)", len(tasks))
	}
	for _, ta := range tasks {
		switch ta.Name {
		case "keep":
			if ta.Trashed() {
				t.Fatalf("keep should not be trashed")
			}
		case "drop":
			if !ta.Trashed() {
				t.Fatalf("drop should be trashed")
			}
		}
	}
}

// TestSyncRunnerTasksLeavesStationAuthoredTasks verifies that a task created via
// the REST API (CreateTask leaves Sync == nil) is not trashed when a
// daemon TOML snapshot omits it: station-authored tasks have no TOML counterpart.
func TestSyncRunnerTasksLeavesStationAuthoredTasks(t *testing.T) {
	svc, repo, _ := newService()
	seedRunner(t, repo, "org-1", "runner-a")

	if _, err := createOne(svc, context.Background(), "org-1", CreateTaskInput{
		RunnerIDs: []string{"runner-a"},
		Name:      "station-task",
		Kind:      domain.KindTask,
	}); err != nil {
		t.Fatalf("CreateTask: %v", err)
	}

	// A daemon sync that knows nothing about the station-authored task.
	got, err := svc.SyncRunnerTasks(context.Background(), "org-1", "runner-a", SyncRunnerTasksInput{
		SyncID: "v1",
		Tasks:  []SyncTaskInput{{Name: "toml-task"}},
	})
	if err != nil {
		t.Fatalf("SyncRunnerTasks: %v", err)
	}
	if got.MarkedOutOfSync != 0 {
		t.Fatalf("MarkedOutOfSync = %d, want 0 (station-authored task must not count)", got.MarkedOutOfSync)
	}

	store, _, _ := repo.Open(context.Background(), "org-1")
	tasks, _ := store.(*fakeRepo).ListTasksByRunnerID(context.Background(), "runner-a")
	for _, ta := range tasks {
		if ta.Name == "station-task" {
			if ta.Sync != nil {
				t.Fatalf("station-task sync = %v, want nil", ta.Sync)
			}
			if ta.Trashed() {
				t.Fatalf("station-task must not be trashed")
			}
		}
	}
}

// TestSyncRunnerTasksConfirmsStationService verifies that a sync leaves a
// station-declared service in place (not trashed, Sync left nil) rather than
// inserting it as a runner-owned task, and that a TOML task named like the
// daemon's local name for it is just a TOML task.
func TestSyncRunnerTasksConfirmsStationService(t *testing.T) {
	svc, repo, _ := newService()
	seedRunner(t, repo, "org-1", "runner-a")

	insts := 2
	created, err := createOne(svc, context.Background(), "org-1", CreateTaskInput{
		RunnerIDs: []string{"runner-a"}, Name: "my-api", Kind: domain.KindService,
		Instances: &insts, Autostart: true, Script: serviceScript(),
	})
	if err != nil {
		t.Fatalf("CreateTask: %v", err)
	}
	svcID := created.Task.ID

	got, err := svc.SyncRunnerTasks(context.Background(), "org-1", "runner-a", SyncRunnerTasksInput{
		SyncID: "sync-1",
		Tasks:  []SyncTaskInput{{Name: "toml-task"}, {Name: "station-web"}},
	})
	if err != nil {
		t.Fatalf("SyncRunnerTasks: %v", err)
	}
	// The TOML tasks are added; the station service is confirmed in place, not re-inserted.
	if got.Added != 2 {
		t.Fatalf("Added = %d, want 2 (only the TOML tasks are new)", got.Added)
	}

	store, _, _ := repo.Open(context.Background(), "org-1")
	tasks, _ := store.(*fakeRepo).ListTasksByRunnerID(context.Background(), "runner-a")
	if len(tasks) != 3 {
		t.Fatalf("tasks = %d, want 3 (no duplicate created for the station service)", len(tasks))
	}
	conf, err := store.(*fakeRepo).GetTaskByID(context.Background(), svcID)
	if err != nil {
		t.Fatalf("GetTaskByID: %v", err)
	}
	// A station-declared service stays station-authored (Sync == nil): the daemon
	// echo only confirms presence, it never makes the row TOML-tracked. Sync is
	// the origin discriminator that drives the addressing key (ULID, not name)
	// and keeps the service deletable station-side.
	if conf.Sync != nil {
		t.Fatalf("station-declared service must stay station-authored (Sync nil), got %v", *conf.Sync)
	}
	if conf.Trashed() {
		t.Fatalf("confirmed service must not be out_of_sync")
	}
	if !conf.Kind.IsService() || conf.Name != "my-api" {
		t.Fatalf("confirmation clobbered the service: kind=%q name=%q", conf.Kind, conf.Name)
	}

	runner, _ := store.(*fakeRepo).GetRunnerByID(context.Background(), "runner-a")
	want := []string{"toml-task", "station-web"}
	if !reflect.DeepEqual(runner.TaskNames, want) {
		t.Fatalf("runner.TaskNames = %v, want %v", runner.TaskNames, want)
	}
}

// TestSyncRunnerTasksDroppedStationServiceStaysPresent verifies that a
// station-declared service is station-authored (Sync == nil): a later snapshot that
// omits it never flags it out_of_sync. The station owns its declaration: the
// daemon dropping it (runner offline, daemon bounce) is not evidence of removal,
// and ReapplyServices re-asserts it on reconnect. It stays deletable station-side
// regardless (the delete gate keys on Sync != nil; see TestDeleteServiceGatedBySync).
func TestSyncRunnerTasksDroppedStationServiceStaysPresent(t *testing.T) {
	svc, repo, _ := newService()
	seedRunner(t, repo, "org-1", "runner-a")

	insts := 1
	created, err := createOne(svc, context.Background(), "org-1", CreateTaskInput{
		RunnerIDs: []string{"runner-a"}, Name: "my-api", Kind: domain.KindService,
		Instances: &insts, Autostart: true, Script: serviceScript(),
	})
	if err != nil {
		t.Fatalf("CreateTask: %v", err)
	}
	svcID := created.Task.ID

	if _, err := svc.SyncRunnerTasks(context.Background(), "org-1", "runner-a", SyncRunnerTasksInput{
		SyncID: "sync-1",
		Tasks:  []SyncTaskInput{},
	}); err != nil {
		t.Fatalf("first sync: %v", err)
	}

	// Daemon no longer reports the service (runner offline / daemon bounce).
	if _, err := svc.SyncRunnerTasks(context.Background(), "org-1", "runner-a", SyncRunnerTasksInput{
		SyncID: "sync-2",
		Tasks:  []SyncTaskInput{},
	}); err != nil {
		t.Fatalf("dropping sync: %v", err)
	}

	store, _, _ := repo.Open(context.Background(), "org-1")
	conf, _ := store.(*fakeRepo).GetTaskByID(context.Background(), svcID)
	if conf.Trashed() {
		t.Fatalf("station-authored service must never be marked out_of_sync")
	}
	if conf.Sync != nil {
		t.Fatalf("station-authored service must keep Sync nil, got %v", *conf.Sync)
	}
}

// TestSyncRunnerTasksStoresConfigReference asserts the station is authoritative:
// a runner-synced task's canonical Script is a camelCase config reference to
// the runner-local task, while the daemon's resolved def is preserved in
// ResolvedScript, and refreshed on every sync.
func TestSyncRunnerTasksStoresConfigReference(t *testing.T) {
	svc, repo, _ := newService()
	seedRunner(t, repo, "org-1", "runner-a")

	resolvedV1 := json.RawMessage(`{"type":"shell","script":"echo hi"}`)
	if _, err := svc.SyncRunnerTasks(context.Background(), "org-1", "runner-a", SyncRunnerTasksInput{
		SyncID: "v1",
		Tasks:  []SyncTaskInput{{Name: "backup", Script: resolvedV1}},
	}); err != nil {
		t.Fatalf("first sync: %v", err)
	}

	store, _, _ := repo.Open(context.Background(), "org-1")
	tasks, _ := store.(*fakeRepo).ListTasksByRunnerID(context.Background(), "runner-a")
	if len(tasks) != 1 {
		t.Fatalf("tasks = %d, want 1", len(tasks))
	}
	got := tasks[0]

	wantScript := `{"type":"config","taskName":"backup"}`
	if string(got.Script) != wantScript {
		t.Fatalf("Script = %s, want %s", got.Script, wantScript)
	}
	if string(got.ResolvedScript) != string(resolvedV1) {
		t.Fatalf("ResolvedScript = %s, want %s", got.ResolvedScript, resolvedV1)
	}

	// A subsequent sync with a changed runner config must refresh the resolved
	// def while keeping the canonical config reference.
	resolvedV2 := json.RawMessage(`{"type":"container","baseImage":"alpine","script":"echo bye"}`)
	if _, err := svc.SyncRunnerTasks(context.Background(), "org-1", "runner-a", SyncRunnerTasksInput{
		SyncID: "v2",
		Tasks:  []SyncTaskInput{{Name: "backup", Script: resolvedV2}},
	}); err != nil {
		t.Fatalf("second sync: %v", err)
	}
	tasks, _ = store.(*fakeRepo).ListTasksByRunnerID(context.Background(), "runner-a")
	got = tasks[0]
	if string(got.Script) != wantScript {
		t.Fatalf("Script after re-sync = %s, want %s (config ref must be re-asserted)", got.Script, wantScript)
	}
	if string(got.ResolvedScript) != string(resolvedV2) {
		t.Fatalf("ResolvedScript after re-sync = %s, want refreshed %s", got.ResolvedScript, resolvedV2)
	}
}

// TestSyncRunnerTasksUpdatesRunnerTaskNames asserts the synced task names are
// mirrored onto the runner row in snapshot order so GET /runners can populate
// the config-reference dropdown.
func TestSyncRunnerTasksUpdatesRunnerTaskNames(t *testing.T) {
	svc, repo, _ := newService()
	seedRunner(t, repo, "org-1", "runner-a")

	if _, err := svc.SyncRunnerTasks(context.Background(), "org-1", "runner-a", SyncRunnerTasksInput{
		SyncID: "s1",
		Tasks:  []SyncTaskInput{{Name: "backup"}, {Name: "healthcheck"}, {Name: "report"}},
	}); err != nil {
		t.Fatalf("sync: %v", err)
	}

	store, _, _ := repo.Open(context.Background(), "org-1")
	runner, err := store.(*fakeRepo).GetRunnerByID(context.Background(), "runner-a")
	if err != nil {
		t.Fatalf("GetRunnerByID: %v", err)
	}
	want := []string{"backup", "healthcheck", "report"}
	if !reflect.DeepEqual(runner.TaskNames, want) {
		t.Fatalf("runner.TaskNames = %v, want %v (snapshot order)", runner.TaskNames, want)
	}

	// Re-sync with a smaller, reordered snapshot: task_names must track it.
	if _, err := svc.SyncRunnerTasks(context.Background(), "org-1", "runner-a", SyncRunnerTasksInput{
		SyncID: "s1",
		Tasks:  []SyncTaskInput{{Name: "report"}, {Name: "backup"}},
	}); err != nil {
		t.Fatalf("re-sync: %v", err)
	}
	runner, _ = store.(*fakeRepo).GetRunnerByID(context.Background(), "runner-a")
	want = []string{"report", "backup"}
	if !reflect.DeepEqual(runner.TaskNames, want) {
		t.Fatalf("runner.TaskNames after re-sync = %v, want %v", runner.TaskNames, want)
	}
}

func TestSyncRunnerTasksUnknownRunner(t *testing.T) {
	svc, _, _ := newService()
	_, err := svc.SyncRunnerTasks(context.Background(), "org-1", "missing", SyncRunnerTasksInput{
		SyncID: "s1",
		Tasks:  []SyncTaskInput{{Name: "x"}},
	})
	if !errors.Is(err, ErrUnknownRunner) {
		t.Fatalf("err = %v, want ErrUnknownRunner", err)
	}
}

// A malformed snapshot is the daemon's fault, so it must be ErrInvalid (400),
// never a 500 or a silently stored default.
func TestSyncRunnerTasksRejectsMalformedSnapshot(t *testing.T) {
	cases := map[string]SyncRunnerTasksInput{
		"duplicate name":  {SyncID: "s1", Tasks: []SyncTaskInput{{Name: "dup"}, {Name: "dup"}}},
		"missing name":    {SyncID: "s1", Tasks: []SyncTaskInput{{}}},
		"missing sync id": {Tasks: []SyncTaskInput{{Name: "a"}}},
	}
	for name, in := range cases {
		svc, repo, _ := newService()
		seedRunner(t, repo, "org-1", "runner-a")
		if _, err := svc.SyncRunnerTasks(context.Background(), "org-1", "runner-a", in); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: err = %v, want ErrInvalid", name, err)
		}
	}
}

// A task the station can't take (a value a newer daemon added, or a bad
// field) is left out on its own; the rest of the catalog still syncs.
func TestSyncRunnerTasksLeavesOutUnusableTasks(t *testing.T) {
	neg := -5
	backoff := domain.RetryBackoff("fibonacci")
	svc, repo, _ := newService()
	seedRunner(t, repo, "org-1", "runner-a")
	sum, err := svc.SyncRunnerTasks(context.Background(), "org-1", "runner-a", SyncRunnerTasksInput{
		SyncID: "s1",
		Tasks: []SyncTaskInput{
			{Name: "unknown kind", Kind: "hook"},
			{Name: "unknown overlap", ConcurrencyBehavior: "replace"},
			{Name: "unknown backoff", RetryBackoff: &backoff},
			{Name: "negative timeout", Timeout: &neg},
			{Name: "ok"},
		},
	})
	if err != nil {
		t.Fatalf("sync: %v", err)
	}
	store, _, _ := repo.Open(context.Background(), "org-1")
	tasks, _ := store.(*fakeRepo).ListTasksByRunnerID(context.Background(), "runner-a")
	if len(tasks) != 1 || tasks[0].Name != "ok" || sum.Added != 1 || sum.Total != 1 {
		t.Fatalf("tasks = %+v, summary = %+v", tasks, sum)
	}
}

// A synced task a later catalog sends in a form this station can't take
// (or the hub left out) keeps its row as it was: it is still in the daemon's
// catalog, so it is neither trashed nor read as renamed.
func TestSyncRunnerTasksLeftOutKeepsExistingRow(t *testing.T) {
	ctx := context.Background()
	svc, repo, _ := newService()
	seedRunner(t, repo, "org-1", "runner-a")
	if _, err := svc.SyncRunnerTasks(ctx, "org-1", "runner-a", SyncRunnerTasksInput{
		SyncID: "s1", Tasks: []SyncTaskInput{{Name: "a"}, {Name: "b"}, {Name: "c"}},
	}); err != nil {
		t.Fatal(err)
	}
	sum, err := svc.SyncRunnerTasks(ctx, "org-1", "runner-a", SyncRunnerTasksInput{
		SyncID: "s2", Tasks: []SyncTaskInput{{Name: "a", Kind: "hook"}, {Name: "c"}}, LeftOut: []string{"b"},
	})
	if err != nil || sum.MarkedOutOfSync != 0 {
		t.Fatalf("sync = %+v, %v; want nothing trashed", sum, err)
	}
	store, _, _ := repo.Open(ctx, "org-1")
	tasks, _ := store.(*fakeRepo).ListTasksByRunnerID(ctx, "runner-a")
	for _, task := range tasks {
		if task.Trashed() {
			t.Errorf("task %q trashed", task.Name)
		}
	}
	if len(tasks) != 3 {
		t.Fatalf("tasks = %+v", tasks)
	}
	if known, _ := svc.TasksHashKnown(ctx, "org-1", "runner-a", "s2"); known {
		t.Fatal("a catalog with tasks left out must not be recorded")
	}
}

// The hub measures a synced spec on the wire; its stored form may run past
// the bound and must still be taken.
func TestNormalizeSyncTaskStoredScriptUnbounded(t *testing.T) {
	big := json.RawMessage(`{"type":"shell","script":"` + string(make([]byte, maxTaskScript)) + `"}`)
	if err := normalizeSyncTask(&SyncTaskInput{Name: "big", Script: big}); err != nil {
		t.Fatal(err)
	}
}

// A TOML service turned into a plain task under the same name becomes a
// task again, so it can be run.
func TestSyncRunnerTasksServiceBackToTask(t *testing.T) {
	svc, repo, _ := newService()
	seedRunner(t, repo, "org-1", "runner-a")
	for _, kind := range []domain.TaskKind{domain.KindService, domain.KindTask} {
		if _, err := svc.SyncRunnerTasks(context.Background(), "org-1", "runner-a", SyncRunnerTasksInput{
			SyncID: "sync-" + string(kind),
			Tasks:  []SyncTaskInput{{Name: "web", Kind: kind}},
		}); err != nil {
			t.Fatalf("sync %s: %v", kind, err)
		}
	}
	store, _, _ := repo.Open(context.Background(), "org-1")
	tasks, _ := store.(*fakeRepo).ListTasksByRunnerID(context.Background(), "runner-a")
	if len(tasks) != 1 || tasks[0].Kind != domain.KindTask {
		t.Fatalf("tasks = %+v, want one plain task", tasks)
	}
}
