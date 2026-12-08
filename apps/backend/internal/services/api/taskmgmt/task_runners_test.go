package taskmgmt

import (
	"context"
	"encoding/json"
	"slices"
	"testing"

	"github.com/runwisp/station-backend/internal/domain"
)

// One task on three runners: the anchor comes first, then the others by
// runner; only the env and schedule differ.
func TestGetTaskRunnersAndDiffers(t *testing.T) {
	svc, repo, _ := newService()
	ctx := context.Background()
	for _, r := range []string{"web-1", "web-2", "web-3"} {
		seedRunner(t, repo, "org-1", r)
	}
	hourly := []ScheduleInput{{Cron: "0 * * * *"}}
	out, err := svc.CreateTask(ctx, "org-1", CreateTaskInput{
		RunnerIDs: []string{"web-1", "web-2", "web-3"}, Name: "backup", Kind: domain.KindTask,
		Script:    json.RawMessage(`{"command":"echo hi"}`),
		Schedules: &hourly,
	})
	if err != nil {
		t.Fatal(err)
	}
	env := map[string]string{"K": "v"}
	if _, err := svc.UpdateTask(ctx, "org-1", out[2].Task.ID, UpdateTaskInput{Env: &env}); err != nil {
		t.Fatal(err)
	}
	other := []ScheduleInput{{Cron: "5 * * * *"}}
	if _, err := svc.UpdateTask(ctx, "org-1", out[0].Task.ID, UpdateTaskInput{Schedules: &other}); err != nil {
		t.Fatal(err)
	}
	if _, err := createOne(svc, ctx, "org-1", CreateTaskInput{RunnerIDs: []string{"web-1"}, Name: "unrelated", Kind: domain.KindTask}); err != nil {
		t.Fatal(err)
	}

	copies, err := svc.GetTaskRunners(ctx, "org-1", out[1].Task.ID)
	if err != nil {
		t.Fatal(err)
	}
	var runners []string
	for _, c := range copies {
		runners = append(runners, c.Task.RunnerID)
	}
	if !slices.Equal(runners, []string{"web-2", "web-1", "web-3"}) {
		t.Fatalf("runners = %v, want the anchor web-2 first, then web-1, web-3", runners)
	}
	if got := Differs(copies); !slices.Equal(got, []string{overrideEnv, overrideSchedules}) {
		t.Fatalf("Differs = %v, want env and schedules", got)
	}
	if got := Differs(copies[:1]); len(got) != 0 {
		t.Fatalf("one copy differs on %v", got)
	}
}

// A runwisp.toml task compares by the script it runs, so a config reference
// matches the Station copy of the same script.
func TestDiffersComparesTheResolvedScript(t *testing.T) {
	sync := "s1"
	toml := domain.Task{Name: "a", Sync: &sync, Script: json.RawMessage(`{"ref":"x"}`), ResolvedScript: json.RawMessage(`{"command": "echo hi"}`)}
	station := domain.Task{Name: "a", Script: json.RawMessage(`{"command":"echo hi"}`)}
	if got := Differs([]TaskWithChildren{{Task: toml}, {Task: station}}); len(got) != 0 {
		t.Fatalf("Differs = %v, want none", got)
	}
	station.Script = json.RawMessage(`{"command":"echo bye"}`)
	if got := Differs([]TaskWithChildren{{Task: toml}, {Task: station}}); !slices.Equal(got, []string{overrideScript}) {
		t.Fatalf("Differs = %v, want script", got)
	}
}
