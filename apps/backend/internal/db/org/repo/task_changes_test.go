package orgrepo

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"testing"
	"time"

	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/domain"
)

func TestTaskChanges(t *testing.T) {
	r := openOrgSchemaRepo(t)
	ctx := context.Background()
	if _, err := r.InsertRunner(ctx, domain.Runner{ID: "r1", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"t1", "t2"} {
		if _, err := r.InsertTask(ctx, domain.Task{ID: id, RunnerID: "r1", Name: id, Kind: domain.KindTask}); err != nil {
			t.Fatal(err)
		}
	}
	change := func(task, id string) domain.TaskChange {
		return domain.TaskChange{
			ID: id, TaskID: task, At: time.UnixMilli(1000).UTC(),
			Action: domain.TaskChangeRestore, Fields: []string{"env"}, SecretsSet: []string{"A"}, SecretsRemoved: []string{"B"},
			RestoredFrom: "0", Before: json.RawMessage(`{"nul":"\u0000"}`), After: json.RawMessage(`{"v":"` + id + `"}`),
		}
	}
	for i := 1; i <= 5; i++ {
		if err := r.InsertTaskChange(ctx, change("t1", fmt.Sprint(i)), 3); err != nil {
			t.Fatal(err)
		}
	}
	if err := r.InsertTaskChange(ctx, change("t2", "5"), 3); err != nil { // the same save on another copy
		t.Fatal(err)
	}

	ids := func(limit int, tasks ...string) (out []string) {
		t.Helper()
		list, err := r.ListTaskChanges(ctx, tasks, limit)
		if err != nil {
			t.Fatal(err)
		}
		for _, c := range list {
			out = append(out, c.TaskID+"/"+c.ID)
		}
		return out
	}
	if got, want := ids(50, "t1", "t2"), []string{"t1/5", "t2/5", "t1/4", "t1/3"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("list = %v, want %v: the oldest pruned, per task", got, want)
	}
	if got, want := ids(1, "t1", "t2"), []string{"t1/5", "t2/5"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("limit 1 = %v, want the one change on both tasks", got)
	}
	got, err := r.GetTaskChange(ctx, "t1", "4")
	if err != nil || !reflect.DeepEqual(got, change("t1", "4")) {
		t.Fatalf("get = %+v, %v", got, err)
	}

	err = r.RewriteTaskChanges(ctx, "t1", func(v json.RawMessage) (json.RawMessage, bool) {
		return json.RawMessage(`{"v":"scrubbed"}`), string(v) == `{"v":"4"}`
	})
	if err != nil {
		t.Fatal(err)
	}
	for task, want := range map[string]string{"4": "scrubbed", "5": "5"} {
		if got, err := r.GetTaskChange(ctx, "t1", task); err != nil || string(got.After) != `{"v":"`+want+`"}` {
			t.Fatalf("after the rewrite, change %s = %s, %v", task, got.After, err)
		}
	}

	if err := r.DeleteTask(ctx, "t1"); err != nil {
		t.Fatal(err)
	}
	if _, err := r.GetTaskChange(ctx, "t1", "5"); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("history outlived its task: %v", err)
	}
	if got := ids(50, "t1", "t2"); !reflect.DeepEqual(got, []string{"t2/5"}) {
		t.Fatalf("after deleting t1: %v", got)
	}
}
