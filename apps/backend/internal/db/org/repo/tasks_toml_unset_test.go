package orgrepo

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/runwisp/station-backend/internal/db/dbtest"
	"github.com/runwisp/station-backend/internal/db/schema"
	"github.com/runwisp/station-backend/internal/domain"
)

// Migration 018 records as overrides the Station edits of fields the TOML
// leaves unset, and nothing else.
func TestMigrationRecordsUnsetFieldOverrides(t *testing.T) {
	r := openOrgSchemaRepo(t)
	ctx := t.Context()
	dbtest.EnsureTask(t, r.db, "seed", "r1") // creates runner r1
	raw, err := schema.OrgFS.ReadFile("org/019_toml_unset_overrides.sql")
	if err != nil {
		t.Fatal(err)
	}
	up, _, _ := strings.Cut(string(raw), "-- +goose Down")

	const unset = `{"CatchUp":"","InputValues":null,"Jitter":null,"LogMaxSize":null,"MaxCatchUpRuns":null,"Priority":null}`
	const set = `{"CatchUp":"all","InputValues":{"a":"b"},"Jitter":1,"LogMaxSize":1,"MaxCatchUpRuns":1,"Priority":1}`
	all := domain.Task{
		CatchUp: domain.MissedRunAll, InputValues: domain.InputValues{"a": "b"}, Jitter: new(1), LogMaxSize: new(int64(1)),
		MaxCatchUpRuns: new(1), Priority: 1,
	}
	every := []string{"catchUp", "inputValues", "jitter", "logMaxSize", "maxCatchUpRuns", "priority"}
	for _, tc := range []struct {
		id, snapshot string
		synced       bool
		task         domain.Task
		pinned, want []string
	}{
		{id: "edited", snapshot: unset, synced: true, task: all, want: every},
		{id: "partly", snapshot: unset, synced: true, task: all, pinned: []string{"jitter", "group"}, want: append([]string{"group"}, every...)},
		{id: "from-toml", snapshot: set, synced: true, task: all},
		{id: "untouched", snapshot: unset, synced: true},
		{id: "station", task: all},
		{id: "no-snapshot", synced: true, task: all},
	} {
		task := tc.task
		task.ID, task.Name, task.RunnerID, task.Script, task.UpdatedAt = tc.id, tc.id, "r1", json.RawMessage(`"true"`), time.UnixMilli(1000)
		task.OverriddenFields = tc.pinned
		if tc.snapshot != "" {
			task.TOMLSnapshot = json.RawMessage(tc.snapshot)
		}
		if tc.synced {
			task.Sync = new("v1")
		}
		if _, err := r.InsertTask(ctx, task); err != nil {
			t.Fatal(err)
		}
		if _, err := r.db.ExecContext(ctx, up); err != nil {
			t.Fatal(err)
		}
		got, err := r.GetTaskByID(ctx, tc.id)
		if err != nil {
			t.Fatal(err)
		}
		slices.Sort(got.OverriddenFields)
		slices.Sort(tc.want)
		if !slices.Equal(got.OverriddenFields, tc.want) {
			t.Errorf("%s: overrides = %v, want %v", tc.id, got.OverriddenFields, tc.want)
		}
	}
}
