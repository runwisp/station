package taskmgmt

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"testing"

	"github.com/runwisp/station-backend/internal/domain"
)

// One edit reaches every listed copy: a Station copy takes it as its value, a
// runwisp.toml copy keeps it as an override, and a copy left out is untouched.
func TestUpdateTaskOnRunnersPinsTOMLCopies(t *testing.T) {
	svc, repo, _ := newService()
	ctx := context.Background()
	for _, r := range []string{"web-1", "web-2", "web-3"} {
		seedRunner(t, repo, "org-1", r)
	}
	toml := syncOne(t, svc, "org-1", "web-1", "v1", SyncTaskInput{Name: "backup", Timeout: new(10)})
	station, err := svc.CreateTask(ctx, "org-1", CreateTaskInput{
		RunnerIDs: []string{"web-2", "web-3"}, Name: "backup", Kind: domain.KindTask,
		Script: json.RawMessage(`{"command":"echo hi"}`),
	})
	if err != nil {
		t.Fatal(err)
	}

	timeout := 99
	hourly := []ScheduleInput{{Cron: "0 * * * *"}}
	out, err := svc.UpdateTaskOnRunners(ctx, "org-1", station[0].Task.ID, []string{"web-1", "web-2"},
		UpdateTaskInput{Timeout: &timeout, Schedules: &hourly}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(out) != 2 || out[0].Task.ID != toml.ID || out[1].Task.ID != station[0].Task.ID {
		t.Fatalf("out = %+v, want web-1's then web-2's copy", out)
	}
	for _, c := range out {
		if c.Task.Timeout == nil || *c.Task.Timeout != 99 || len(c.Schedules) != 1 {
			t.Fatalf("%s: timeout %v schedules %d", c.Task.RunnerID, c.Task.Timeout, len(c.Schedules))
		}
	}
	if !slices.Contains(out[0].Task.OverriddenFields, overrideTimeout) || !slices.Contains(out[0].Task.OverriddenFields, overrideSchedules) {
		t.Fatalf("toml copy overrides = %v, want timeout and schedules", out[0].Task.OverriddenFields)
	}
	if len(out[1].Task.OverriddenFields) != 0 {
		t.Fatalf("station copy overrides = %v", out[1].Task.OverriddenFields)
	}
	left, err := svc.GetTask(ctx, "org-1", station[1].Task.ID)
	if err != nil {
		t.Fatal(err)
	}
	if left.Task.Timeout != nil || len(left.Schedules) != 0 {
		t.Fatalf("web-3 changed: timeout %v schedules %d", left.Task.Timeout, len(left.Schedules))
	}
}

// A rename renames every Station copy, and fails naming the runwisp.toml
// runner, which can only be renamed in its TOML.
func TestUpdateTaskOnRunnersRename(t *testing.T) {
	svc, repo, _ := newService()
	ctx := context.Background()
	for _, r := range []string{"web-1", "web-2", "web-3"} {
		seedRunner(t, repo, "org-1", r)
	}
	syncOne(t, svc, "org-1", "web-3", "v1", SyncTaskInput{Name: "backup"})
	station, err := svc.CreateTask(ctx, "org-1", CreateTaskInput{
		RunnerIDs: []string{"web-1", "web-2"}, Name: "backup", Kind: domain.KindTask,
		Script: json.RawMessage(`{"command":"echo hi"}`),
	})
	if err != nil {
		t.Fatal(err)
	}
	name := "nightly"
	out, err := svc.UpdateTaskOnRunners(ctx, "org-1", station[0].Task.ID, []string{"web-1", "web-2"}, UpdateTaskInput{Name: &name}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if out[0].Task.Name != "nightly" || out[1].Task.Name != "nightly" {
		t.Fatalf("names = %q, %q", out[0].Task.Name, out[1].Task.Name)
	}
	back := "backup"
	_, err = svc.UpdateTaskOnRunners(ctx, "org-1", station[0].Task.ID, []string{"web-1"}, UpdateTaskInput{Name: &back}, nil)
	if err != nil {
		t.Fatal(err)
	}
	other := "weekly"
	_, err = svc.UpdateTaskOnRunners(ctx, "org-1", station[0].Task.ID, []string{"web-1", "web-3"}, UpdateTaskInput{Name: &other}, nil)
	re, ok := errors.AsType[*RunnerError](err)
	if !ok || re.RunnerID != "web-3" || !errors.Is(err, ErrInvalid) {
		t.Fatalf("err = %v, want ErrInvalid on web-3", err)
	}
}

// A runner without the task, or listed twice, refuses the whole request.
func TestUpdateTaskOnRunnersRunnerErrors(t *testing.T) {
	svc, repo, _ := newService()
	ctx := context.Background()
	for _, r := range []string{"web-1", "web-2"} {
		seedRunner(t, repo, "org-1", r)
	}
	task, err := createOne(svc, ctx, "org-1", CreateTaskInput{RunnerIDs: []string{"web-1"}, Name: "backup", Kind: domain.KindTask})
	if err != nil {
		t.Fatal(err)
	}
	desc := "x"
	_, err = svc.UpdateTaskOnRunners(ctx, "org-1", task.Task.ID, []string{"web-1", "web-2"}, UpdateTaskInput{Description: &desc}, nil)
	if re, ok := errors.AsType[*RunnerError](err); !ok || re.RunnerID != "web-2" || !errors.Is(err, ErrTaskNotFound) {
		t.Fatalf("err = %v, want ErrTaskNotFound on web-2", err)
	}
	_, err = svc.UpdateTaskOnRunners(ctx, "org-1", task.Task.ID, []string{"web-1", "web-1"}, UpdateTaskInput{Description: &desc}, nil)
	if !errors.Is(err, ErrInvalid) {
		t.Fatalf("err = %v, want ErrInvalid for a repeated runner", err)
	}
}

// A trigger target on the anchor's runner maps to the same-named task on
// each runner; one on another runner stays; a runner without it refuses.
func TestResolveTriggersOnRunners(t *testing.T) {
	svc, repo, _ := newService()
	ctx := context.Background()
	for _, r := range []string{"web-1", "web-2", "db"} {
		seedRunner(t, repo, "org-1", r)
	}
	mk := func(runners []string, name string) []TaskWithChildren {
		out, err := svc.CreateTask(ctx, "org-1", CreateTaskInput{RunnerIDs: runners, Name: name, Kind: domain.KindTask})
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	build := mk([]string{"web-1", "web-2"}, "build")
	deploy := mk([]string{"web-1", "web-2"}, "deploy")
	notify := mk([]string{"db"}, "notify")
	lone := mk([]string{"web-1"}, "lone")

	in := []TriggerInput{{TargetTaskID: deploy[0].Task.ID}, {TargetTaskID: notify[0].Task.ID}}
	got, err := svc.ResolveTriggersOnRunners(ctx, "org-1", build[0].Task.ID, []string{"web-1", "web-2"}, in)
	if err != nil {
		t.Fatal(err)
	}
	if got["web-1"][0].TargetTaskID != deploy[0].Task.ID || got["web-2"][0].TargetTaskID != deploy[1].Task.ID {
		t.Fatalf("deploy maps to %v", got)
	}
	if got["web-2"][1].TargetTaskID != notify[0].Task.ID {
		t.Fatalf("notify on db moved: %v", got["web-2"])
	}
	_, err = svc.ResolveTriggersOnRunners(ctx, "org-1", build[0].Task.ID, []string{"web-1", "web-2"}, []TriggerInput{{TargetTaskID: lone[0].Task.ID}})
	if re, ok := errors.AsType[*RunnerError](err); !ok || re.RunnerID != "web-2" || !errors.Is(err, ErrUnknownTriggerTarget) {
		t.Fatalf("err = %v, want ErrUnknownTriggerTarget on web-2", err)
	}
}
