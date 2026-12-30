package taskmgmt

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/platform/secretbox"
)

// The history follows a new task field by itself, as long as UpdateTaskInput
// and domain.Task name it alike and an optional one can be cleared.
func TestDefinitionFieldsCoverUpdateInput(t *testing.T) {
	apart := []string{"RunnerID", "Schedules", "Triggers", "Clear", "Secrets"}
	covered := map[string]definitionField{}
	for _, f := range definitionFields {
		covered[f.key] = f
	}
	in, task := reflect.TypeFor[UpdateTaskInput](), reflect.TypeFor[domain.Task]()
	for _, f := range reflect.VisibleFields(in) {
		if !f.IsExported() || slices.Contains(apart, f.Name) {
			continue
		}
		key := strings.ToLower(f.Name[:1]) + f.Name[1:]
		d, ok := covered[key]
		if !ok {
			t.Errorf("UpdateTaskInput.%s has no domain.Task field of its name, so the history would miss it", f.Name)
			continue
		}
		switch tt := task.FieldByIndex(d.task).Type; {
		case tt == f.Type: // optional: unset is restored through Clear
			if _, ok := ClearableFields[key]; !ok {
				t.Errorf("%s can be unset but is not in ClearableFields, so a restore couldn't unset it", key)
			}
		case reflect.PointerTo(tt) != f.Type:
			t.Errorf("%s is %s in UpdateTaskInput and %s in domain.Task", key, f.Type, tt)
		}
	}
	for key := range overrideFields {
		if _, ok := covered[key]; !ok {
			t.Errorf("override key %s is not a definition field", key)
		}
	}
}

func history(t *testing.T, svc *Service, ids ...string) []domain.TaskChange {
	t.Helper()
	out, err := svc.ListTaskChanges(context.Background(), "org-1", ids)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func changeOf(t *testing.T, svc *Service, id string, c domain.TaskChange) ChangeOnCopy {
	t.Helper()
	out, err := svc.GetTaskChange(context.Background(), "org-1", c.ID, []string{id})
	if err != nil {
		t.Fatal(err)
	}
	return out[0]
}

func mustUpdate(t *testing.T, svc *Service, id string, in UpdateTaskInput) TaskWithChildren {
	t.Helper()
	out, err := svc.UpdateTask(context.Background(), "org-1", id, in)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func mustRestore(t *testing.T, svc *Service, id, runnerID string, c domain.TaskChange) TaskWithChildren {
	t.Helper()
	out, err := svc.RestoreTaskChange(context.Background(), "org-1", id, c.ID, []string{runnerID})
	if err != nil {
		t.Fatal(err)
	}
	return out[0]
}

func withSecrets(t *testing.T, svc *Service) {
	t.Helper()
	box, err := secretbox.New(bytes.Repeat([]byte{3}, 32))
	if err != nil {
		t.Fatal(err)
	}
	svc.SetSecrets(box)
}

// A save keeps the version it replaced; restoring it brings every field back,
// the unset ones too, and is a change that can be undone itself. A save that
// changes nothing leaves no entry.
func TestRestoreStationTask(t *testing.T) {
	svc, repo, _ := newService()
	seedRunner(t, repo, "org-1", "r1")
	target, err := createOne(svc, context.Background(), "org-1", CreateTaskInput{RunnerIDs: []string{"r1"}, Name: "next", Kind: domain.KindTask})
	if err != nil {
		t.Fatal(err)
	}
	created, err := createOne(svc, context.Background(), "org-1", CreateTaskInput{
		RunnerIDs: []string{"r1"}, Name: "job", Kind: domain.KindTask, Timeout: new(10), Env: map[string]string{"A": "1"},
		Schedules: &[]ScheduleInput{{Cron: "0 1 * * *"}}, Triggers: &[]TriggerInput{{TargetTaskID: target.Task.ID}},
	})
	if err != nil {
		t.Fatal(err)
	}
	id := created.Task.ID
	mustUpdate(t, svc, id, UpdateTaskInput{Timeout: new(10)})
	if got := history(t, svc, id); len(got) != 0 {
		t.Fatalf("an unchanged save left %d changes", len(got))
	}

	broken := json.RawMessage(`{"type":"shell","script":"rm -rf"}`)
	edited := mustUpdate(t, svc, id, UpdateTaskInput{
		Name: new("job2"), Script: &broken, Clear: []string{"timeout"}, MaxRetries: new(3), Failures: &[]string{},
		Env: &map[string]string{}, Schedules: &[]ScheduleInput{}, Triggers: &[]TriggerInput{},
	})
	saved := history(t, svc, id)
	want := []string{"env", "failures", "maxRetries", "name", "schedules", "script", "timeout", "triggers"}
	if len(saved) != 1 || !slices.Equal(saved[0].Fields, want) || saved[0].Action != domain.TaskChangeUpdate {
		t.Fatalf("history = %+v, want one update of %v", saved, want)
	}

	c := changeOf(t, svc, id, saved[0])
	if !slices.Equal(c.RestoreFields, want) || string(c.Before.Task.Script) != string(testScript) || string(c.After.Task.Script) != string(broken) {
		t.Fatalf("restore fields %v, before %s, after %s", c.RestoreFields, c.Before.Task.Script, c.After.Task.Script)
	}
	got := mustRestore(t, svc, id, "r1", saved[0])
	if f := changedFields(created.Task, got.Task, false, false); len(f) != 0 {
		t.Fatalf("after the restore %v still differ", f)
	}
	if !sameScheduleSet(schedulesAsInput(got.Schedules), schedulesAsInput(created.Schedules)) || !sameTriggers(got.Triggers, created.Triggers) {
		t.Fatalf("schedules %v, triggers %v", got.Schedules, got.Triggers)
	}
	if left := changeOf(t, svc, id, saved[0]).RestoreFields; len(left) != 0 {
		t.Fatalf("restoring again would change %v", left)
	}

	all := history(t, svc, id)
	if len(all) != 2 || all[0].Action != domain.TaskChangeRestore || all[0].RestoredFrom != saved[0].ID {
		t.Fatalf("history after the restore = %+v", all)
	}
	undone := mustRestore(t, svc, id, "r1", all[0])
	if f := changedFields(edited.Task, undone.Task, false, false); len(f) != 0 || len(undone.Schedules) != 0 || undone.Task.Failures == nil {
		t.Fatalf("undoing the restore left %v different", f)
	}
}

// A restore says which trigger targets are gone and leaves them out.
func TestRestoreDropsMissingTriggerTarget(t *testing.T) {
	svc, repo, _ := newService()
	seedRunner(t, repo, "org-1", "r1")
	ctx := context.Background()
	mk := func(name string, triggers ...TriggerInput) string {
		out, err := createOne(svc, ctx, "org-1", CreateTaskInput{RunnerIDs: []string{"r1"}, Name: name, Kind: domain.KindTask, Triggers: &triggers})
		if err != nil {
			t.Fatal(err)
		}
		return out.Task.ID
	}
	gone, stays := mk("gone"), mk("stays")
	id := mk("job", TriggerInput{TargetTaskID: gone}, TriggerInput{TargetTaskID: stays})
	mustUpdate(t, svc, id, UpdateTaskInput{Triggers: &[]TriggerInput{}})
	if err := svc.DeleteTask(ctx, "org-1", gone); err != nil {
		t.Fatal(err)
	}
	saved := history(t, svc, id)[0]
	if c := changeOf(t, svc, id, saved); !slices.Equal(c.MissingTargets, []string{"r1/gone"}) {
		t.Fatalf("missing targets = %v", c.MissingTargets)
	}
	if got := mustRestore(t, svc, id, "r1", saved); len(got.Triggers) != 1 || got.Triggers[0].TargetTaskID != stays {
		t.Fatalf("triggers = %v", got.Triggers)
	}
}

// One save on several runners is one change, and restores as one.
func TestHistoryAcrossRunners(t *testing.T) {
	svc, repo, _ := newService()
	runners := []string{"r1", "r2", "r3"}
	for _, r := range runners {
		seedRunner(t, repo, "org-1", r)
	}
	ctx := context.Background()
	out, err := svc.CreateTask(ctx, "org-1", CreateTaskInput{RunnerIDs: runners, Name: "job", Kind: domain.KindTask, Script: testScript})
	if err != nil {
		t.Fatal(err)
	}
	ids := []string{out[0].Task.ID, out[1].Task.ID, out[2].Task.ID}
	mustUpdate(t, svc, ids[1], UpdateTaskInput{Description: new("r2's own")})
	if _, err := svc.UpdateTaskOnRunners(ctx, "org-1", ids[0], runners[:2], UpdateTaskInput{Description: new("both")}, nil); err != nil {
		t.Fatal(err)
	}
	all := history(t, svc, ids...)
	if len(all) != 3 || all[0].ID != all[1].ID || all[2].ID == all[0].ID {
		t.Fatalf("history = %+v, want the shared save on two copies, then r2's", all)
	}
	if _, err := svc.RestoreTaskChange(ctx, "org-1", ids[0], all[0].ID, runners); !errors.Is(err, ErrChangeNotFound) {
		t.Fatalf("restoring a copy the save left out: err = %v", err)
	}
	restored, err := svc.RestoreTaskChange(ctx, "org-1", ids[0], all[0].ID, runners[:2])
	if err != nil || restored[0].Task.Description != "" || restored[1].Task.Description != "r2's own" {
		t.Fatalf("restored %+v, err %v", restored, err)
	}
	if again := history(t, svc, ids...); again[0].ID != again[1].ID || again[0].Action != domain.TaskChangeRestore {
		t.Fatalf("the restore is not one change: %+v", again[:2])
	}
}

// On a runwisp.toml task a restore brings back the overrides: what was
// overridden is again, what followed the file follows it as it is today.
func TestRestoreTOMLTask(t *testing.T) {
	svc, repo, _ := newService()
	seedRunner(t, repo, "org-1", "runner-a")
	item := SyncTaskInput{Name: "job", Group: "old", Timeout: new(10), Script: shellScript, Schedules: []ScheduleInput{{Cron: "0 1 * * *"}}}
	id := syncOne(t, svc, "org-1", "runner-a", "v1", item).ID
	if got := history(t, svc, id); len(got) != 0 {
		t.Fatalf("a sync left %d changes", len(got))
	}
	mustUpdate(t, svc, id, UpdateTaskInput{Timeout: new(20)})
	script := json.RawMessage(`{"type":"shell","script":"override"}`)
	mustUpdate(t, svc, id, UpdateTaskInput{Timeout: new(30), Group: new("mine"), Script: &script, Schedules: &[]ScheduleInput{}})
	saved := history(t, svc, id)[0]

	// The file moves on: the group and the schedule are the file's again.
	item.Group, item.Schedules = "new", []ScheduleInput{{Cron: "0 2 * * *"}}
	syncAll(t, svc, "v2", item)

	if c := changeOf(t, svc, id, saved); string(c.Before.Task.Script) != string(shellScript) || string(c.Restored.Task.Script) != string(shellScript) || string(c.Now.Task.Script) != string(script) {
		t.Fatalf("scripts: before %s, now %s, restored %s", c.Before.Task.Script, c.Now.Task.Script, c.Restored.Task.Script)
	}
	got := mustRestore(t, svc, id, "runner-a", saved)
	if !slices.Equal(got.Task.OverriddenFields, []string{"timeout"}) || *got.Task.Timeout != 20 || got.Task.Group != "new" ||
		!domain.IsConfigScript(got.Task.Script) || len(got.Schedules) != 1 || got.Schedules[0].Cron != "0 2 * * *" {
		t.Fatalf("restored %+v with %v", got.Task, got.Schedules)
	}

	// A reset is a change too, and undoing it overrides the field again.
	if _, err := svc.ClearTaskOverrides(context.Background(), "org-1", id, nil); err != nil {
		t.Fatal(err)
	}
	reset := history(t, svc, id)[0]
	if reset.Action != domain.TaskChangeReset || !slices.Equal(reset.Fields, []string{"timeout"}) {
		t.Fatalf("reset = %+v", reset)
	}
	if got := mustRestore(t, svc, id, "runner-a", reset); *got.Task.Timeout != 20 || !slices.Equal(got.Task.OverriddenFields, []string{"timeout"}) {
		t.Fatalf("undone reset: %+v", got.Task)
	}
}

// A runwisp.toml task that takes a Station task over leaves the Station
// version in the history, restorable as overrides.
func TestHistoryKeepsAdoptedStationTask(t *testing.T) {
	svc, repo, _ := newService()
	seedRunner(t, repo, "org-1", "runner-a")
	mine := json.RawMessage(`{"type":"shell","script":"mine"}`)
	created, err := createOne(svc, context.Background(), "org-1", CreateTaskInput{RunnerIDs: []string{"runner-a"}, Name: "job", Kind: domain.KindTask, Script: mine})
	if err != nil {
		t.Fatal(err)
	}
	id := created.Task.ID
	syncAll(t, svc, "v1", SyncTaskInput{Name: "job", Script: shellScript})
	saved := history(t, svc, id)
	if len(saved) != 1 || saved[0].Action != domain.TaskChangeAdopt {
		t.Fatalf("history = %+v", saved)
	}
	if got := mustRestore(t, svc, id, "runner-a", saved[0]); string(got.Task.Script) != string(mine) || !hasOverride(got.Task, overrideScript) {
		t.Fatalf("restored %+v", got.Task)
	}
}

// No stored version holds a secret's value, also not one that was plain when
// the version was saved, and a restore says what it can't bring back.
func TestHistoryHoldsNoSecretValues(t *testing.T) {
	svc, repo, _ := newService()
	withSecrets(t, svc)
	seedRunner(t, repo, "org-1", "r1")
	script := json.RawMessage(`{"type":"shell","script":"curl -u me:hunter2 x"}`)
	created, err := createOne(svc, context.Background(), "org-1", CreateTaskInput{
		RunnerIDs: []string{"r1"}, Name: "job", Kind: domain.KindTask, Script: script,
		Env:     map[string]string{"TOKEN": "hunter2", "URL": "http://me:hunter2@x", "PLAIN": "1", "N": "x"},
		Secrets: map[string]*domain.SecretInput{"OLD": secretVal("0ldvalue"), "STAYS": secretVal("stays-value")},
	})
	if err != nil {
		t.Fatal(err)
	}
	id := created.Task.ID
	clean := json.RawMessage(`{"type":"shell","script":"curl -u me:$TOKEN x"}`)
	mustUpdate(t, svc, id, UpdateTaskInput{Priority: new(5)})
	mustUpdate(t, svc, id, UpdateTaskInput{
		Script: &clean, Env: &map[string]string{"URL": "http://x", "PLAIN": "2"},
		Secrets: map[string]*domain.SecretInput{"TOKEN": secretVal("hunter2"), "N": secretVal("x"), "OLD": nil, "STAYS": secretVal("rotated-value")},
	})

	all := repo.Get("org-1").Changes[id]
	for _, c := range all {
		stored := string(c.Before) + string(c.After)
		for _, value := range []string{"hunter2", "0ldvalue", "stays-value", "rotated-value", created.Task.Secrets["OLD"]} {
			if strings.Contains(stored, value) {
				t.Errorf("change %s holds %q: %s", c.ID, value, stored)
			}
		}
	}
	saved := history(t, svc, id)[0]
	if !slices.Equal(saved.SecretsSet, []string{"N", "STAYS", "TOKEN"}) || !slices.Equal(saved.SecretsRemoved, []string{"OLD"}) {
		t.Fatalf("secrets set %v, removed %v", saved.SecretsSet, saved.SecretsRemoved)
	}
	c := changeOf(t, svc, id, saved)
	if !slices.Equal(c.MissingSecrets, []string{"OLD"}) || !slices.Equal(c.KeptSecrets, []string{"N", "STAYS", "TOKEN"}) || !slices.Equal(c.MaskedFields, []string{"script"}) {
		t.Fatalf("notes = %+v", c.RestoreNotes)
	}

	got := mustRestore(t, svc, id, "r1", saved)
	if string(got.Task.Script) != string(clean) || !reflect.DeepEqual(got.Task.Env, map[string]string{"URL": "http://x", "PLAIN": "1"}) ||
		!slices.Equal(secretNames(got.Task.Secrets), []string{"N", "STAYS", "TOKEN"}) {
		t.Fatalf("restored script %s, env %v, secrets %v", got.Task.Script, got.Task.Env, secretNames(got.Task.Secrets))
	}
}

// A runwisp.toml task's parameters come and go with its script override (see
// checkParamsFollowScript), and a restore brings both back or drops both.
func TestRestoreParametersWithTheScript(t *testing.T) {
	svc, repo, _ := newService()
	seedRunner(t, repo, "org-1", "runner-a")
	ctx := context.Background()
	toml := domain.InputDefinition{"target": {Kind: domain.TaskParamArg, Type: domain.TaskParamTypeString}}
	syncAll(t, svc, "v1", SyncTaskInput{Name: "job", Script: shellScript, InputDefinition: toml})
	id := mustTaskID(t, svc, "org-1", "runner-a", "job")
	script, own := json.RawMessage(`{"type":"shell","script":"mine"}`), domain.InputDefinition{"--level": {Kind: domain.TaskParamOption}}
	mustUpdate(t, svc, id, UpdateTaskInput{Script: &script, InputDefinition: &own, WarnAfter: new(60)})
	overridden := history(t, svc, id)[0]
	if _, err := svc.ClearTaskOverrides(ctx, "org-1", id, []string{overrideScript}); err != nil {
		t.Fatal(err)
	}
	reset := history(t, svc, id)[0]
	if want := []string{overrideInputDefinition, overrideScript}; !slices.Equal(reset.Fields, want) {
		t.Fatalf("the reset changed %v, want %v", reset.Fields, want)
	}

	got := mustRestore(t, svc, id, "runner-a", reset).Task
	if string(got.Script) != string(script) || !reflect.DeepEqual(got.InputDefinition, own) || !hasOverride(got, overrideInputDefinition) {
		t.Fatalf("undoing the reset: script %s, params %+v, overrides %v", got.Script, got.InputDefinition, got.OverriddenFields)
	}
	got = mustRestore(t, svc, id, "runner-a", overridden).Task
	if len(got.OverriddenFields) != 0 || !reflect.DeepEqual(got.InputDefinition, toml) || got.WarnAfter != nil {
		t.Fatalf("undoing the override: params %+v, warnAfter %v, overrides %v", got.InputDefinition, got.WarnAfter, got.OverriddenFields)
	}
}
