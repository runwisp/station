package taskmgmt

import (
	"context"
	"errors"
	"testing"

	"github.com/runwisp/station-backend/internal/domain"
)

// A daemon that sends jitter / catchUp / maxCatchUpRuns lands them on the task.
func TestSyncStoresSchedulerKnobs(t *testing.T) {
	svc, repo, _ := newService()
	seedRunner(t, repo, "org-1", "runner-a")

	got := syncOne(t, svc, "org-1", "runner-a", "v1", SyncTaskInput{
		Name: "job", Jitter: new(5000), CatchUp: domain.MissedRunAll, MaxCatchUpRuns: new(7),
	})
	if got.Jitter == nil || *got.Jitter != 5000 {
		t.Errorf("Jitter = %v, want 5000", got.Jitter)
	}
	if got.CatchUp != domain.MissedRunAll {
		t.Errorf("CatchUp = %q, want all", got.CatchUp)
	}
	if got.MaxCatchUpRuns == nil || *got.MaxCatchUpRuns != 7 {
		t.Errorf("MaxCatchUpRuns = %v, want 7", got.MaxCatchUpRuns)
	}
}

// Keys taken out of the TOML clear their fields, unless the operator set them.
func TestSyncClearsFieldsRemovedFromTOML(t *testing.T) {
	svc, repo, _ := newService()
	seedRunner(t, repo, "org-1", "runner-a")

	synced := syncOne(t, svc, "org-1", "runner-a", "v1", SyncTaskInput{
		Name: "job", Jitter: new(5000), CatchUp: domain.MissedRunSkip, MaxCatchUpRuns: new(7), LogMaxSize: new(int64(1024)),
		InputDefinition: domain.InputDefinition{"P": {Kind: domain.TaskParamEnv, Type: domain.TaskParamTypeString}},
	})
	if _, err := svc.UpdateTask(t.Context(), "org-1", synced.ID, UpdateTaskInput{Priority: new(3), LogMaxSize: new(int64(2048))}); err != nil {
		t.Fatalf("UpdateTask: %v", err)
	}
	got := syncOne(t, svc, "org-1", "runner-a", "v2", SyncTaskInput{Name: "job"})

	if got.Jitter != nil || got.CatchUp != "" || got.MaxCatchUpRuns != nil || got.InputDefinition != nil {
		t.Errorf("fields gone from the TOML kept: jitter=%v catchUp=%q max=%v params=%v", got.Jitter, got.CatchUp, got.MaxCatchUpRuns, got.InputDefinition)
	}
	if got.Priority != 3 || got.LogMaxSize == nil || *got.LogMaxSize != 2048 {
		t.Errorf("Station edits lost: priority=%d logMaxSize=%v", got.Priority, got.LogMaxSize)
	}
}

// New values from the daemon track TOML until the operator overrides the field.
func TestSyncSchedulerKnobsRespectOverrides(t *testing.T) {
	svc, repo, _ := newService()
	seedRunner(t, repo, "org-1", "runner-a")

	synced := syncOne(t, svc, "org-1", "runner-a", "v1", SyncTaskInput{
		Name: "job", Jitter: new(1000), CatchUp: domain.MissedRunLatest,
	})

	jitter := 42
	if _, err := svc.UpdateTask(context.Background(), "org-1", synced.ID, UpdateTaskInput{Jitter: &jitter}); err != nil {
		t.Fatalf("UpdateTask: %v", err)
	}

	after := syncOne(t, svc, "org-1", "runner-a", "v2", SyncTaskInput{
		Name: "job", Jitter: new(2000), CatchUp: domain.MissedRunAll,
	})
	if after.Jitter == nil || *after.Jitter != 42 {
		t.Errorf("overridden jitter = %v, want sticky 42", after.Jitter)
	}
	if after.CatchUp != domain.MissedRunAll {
		t.Errorf("non-overridden catchUp = %q, want all", after.CatchUp)
	}

	// Clearing the override lets TOML win again on the next sync.
	if _, err := svc.ClearTaskOverrides(context.Background(), "org-1", synced.ID, []string{overrideJitter}); err != nil {
		t.Fatalf("ClearTaskOverrides: %v", err)
	}
	reverted := syncOne(t, svc, "org-1", "runner-a", "v3", SyncTaskInput{Name: "job", Jitter: new(2000)})
	if reverted.Jitter == nil || *reverted.Jitter != 2000 {
		t.Errorf("jitter after clear = %v, want 2000", reverted.Jitter)
	}
}

func TestSyncRejectsInvalidSchedulerKnobs(t *testing.T) {
	for name, task := range map[string]SyncTaskInput{
		"bad catchUp":   {Name: "job", CatchUp: "sometimes"},
		"zero max runs": {Name: "job", MaxCatchUpRuns: new(0)},
		"negative":      {Name: "job", Jitter: new(-1)},
		"over cap":      {Name: "job", Jitter: new(JitterCapMS + 1)},
	} {
		if err := normalizeSyncTask(&task); !errors.Is(err, ErrInvalidCatchUp) && !errors.Is(err, ErrInvalidJitter) {
			t.Errorf("%s: err = %v, want invalid catchUp/jitter", name, err)
		}
	}
}
