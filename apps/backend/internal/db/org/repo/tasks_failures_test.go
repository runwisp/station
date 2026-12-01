package orgrepo

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/runwisp/station-backend/internal/db/dbtest"
	"github.com/runwisp/station-backend/internal/domain"
)

// A task's failures list keeps nil (the default policy, NULL) apart from
// empty (nothing fails, '[]') through insert, update and read.
func TestTaskFailuresNilVersusEmpty(t *testing.T) {
	r := openOrgSchemaRepo(t)
	ctx := context.Background()
	dbtest.EnsureTask(t, r.db, "seed", "r1") // creates runner r1
	for id, failures := range map[string][]string{"def": nil, "none": {}, "some": {"timeout"}} {
		task := domain.Task{ID: id, RunnerID: "r1", Name: id, Script: json.RawMessage(`"true"`), UpdatedAt: time.UnixMilli(1000), Failures: failures}
		if _, err := r.InsertTask(ctx, task); err != nil {
			t.Fatal(err)
		}
		got, err := r.GetTaskByID(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		if (got.Failures == nil) != (failures == nil) || len(got.Failures) != len(failures) {
			t.Errorf("%s: read back %#v, want %#v", id, got.Failures, failures)
		}
	}

	// Update flips both ways.
	got, _ := r.GetTaskByID(ctx, "def")
	got.Failures = []string{}
	if got, _ = r.UpdateTask(ctx, got); got.Failures == nil {
		t.Error("update to [] read back as nil")
	}
	got.Failures = nil
	if got, _ = r.UpdateTask(ctx, got); got.Failures != nil {
		t.Errorf("update to nil read back as %#v", got.Failures)
	}
}

// manual_trigger survives insert, update and read, and defaults to allowed.
func TestTaskManualTrigger(t *testing.T) {
	r := openOrgSchemaRepo(t)
	ctx := context.Background()
	dbtest.EnsureTask(t, r.db, "seed", "r1") // creates runner r1
	if got, err := r.GetTaskByID(ctx, "seed"); err != nil || got.NoManualTrigger {
		t.Fatalf("seed: NoManualTrigger=%v err=%v, want the default (allowed)", got.NoManualTrigger, err)
	}
	task := domain.Task{ID: "locked", RunnerID: "r1", Name: "locked", Script: json.RawMessage(`"true"`), UpdatedAt: time.UnixMilli(1000), NoManualTrigger: true}
	got, err := r.InsertTask(ctx, task)
	if err != nil || !got.NoManualTrigger {
		t.Fatalf("insert: NoManualTrigger=%v err=%v", got.NoManualTrigger, err)
	}
	got.NoManualTrigger = false
	if got, err = r.UpdateTask(ctx, got); err != nil || got.NoManualTrigger {
		t.Fatalf("update: NoManualTrigger=%v err=%v", got.NoManualTrigger, err)
	}
}
