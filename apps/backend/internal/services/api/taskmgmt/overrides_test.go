package taskmgmt

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"sort"
	"testing"

	"github.com/runwisp/station-backend/internal/domain"
)

// syncOne is a one-task snapshot helper: pushes a single TOML task/service for
// the runner and returns the reconciled row.
func syncOne(t *testing.T, svc *Service, orgID, runnerID, syncID string, item SyncTaskInput) domain.Task {
	t.Helper()
	if _, err := svc.SyncRunnerTasks(context.Background(), orgID, runnerID, SyncRunnerTasksInput{
		SyncID: syncID,
		Tasks:  []SyncTaskInput{item},
	}); err != nil {
		t.Fatalf("sync %q: %v", syncID, err)
	}
	got, err := svc.GetTask(context.Background(), orgID, mustTaskID(t, svc, orgID, runnerID, item.Name))
	if err != nil {
		t.Fatalf("get synced task: %v", err)
	}
	return got.Task
}

func mustTaskID(t *testing.T, svc *Service, orgID, runnerID, name string) string {
	t.Helper()
	page, err := svc.ListTaskPage(context.Background(), orgID, domain.TaskListFilter{Limit: 200})
	if err != nil {
		t.Fatalf("list tasks: %v", err)
	}
	for _, ta := range page.Tasks {
		if ta.RunnerID == runnerID && ta.Name == name {
			return ta.ID
		}
	}
	t.Fatalf("task %q not found", name)
	return ""
}

// TestUpdateTaskRecordsOverridesOnSyncedTask asserts that editing a TOML-synced
// task (Sync != nil) records each patched field's canonical key in
// OverriddenFields, so a later sync keeps the operator's value.
func TestUpdateTaskRecordsOverridesOnSyncedTask(t *testing.T) {
	svc, repo, _ := newService()
	seedRunner(t, repo, "org-1", "runner-a")

	synced := syncOne(t, svc, "org-1", "runner-a", "v1", SyncTaskInput{
		Name: "job", Group: "g1", Timeout: new(10),
	})

	timeout := 99
	group := "operator-group"
	updated, err := svc.UpdateTask(context.Background(), "org-1", synced.ID, UpdateTaskInput{
		Timeout: &timeout,
		Group:   &group,
	})
	if err != nil {
		t.Fatalf("UpdateTask: %v", err)
	}

	got := append([]string(nil), updated.Task.OverriddenFields...)
	sort.Strings(got)
	want := []string{overrideGroup, overrideTimeout}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("OverriddenFields = %v, want %v", got, want)
	}
}

// TestUpdateTaskUnchangedFieldsAreNotOverrides: the dashboard PATCHes the whole
// form on save, so a field sent with its current value must not pin it against
// later runwisp.toml changes. Clear resets a field and counts as an edit.
func TestUpdateTaskUnchangedFieldsAreNotOverrides(t *testing.T) {
	svc, repo, _ := newService()
	seedRunner(t, repo, "org-1", "runner-a")

	synced := syncOne(t, svc, "org-1", "runner-a", "v1", SyncTaskInput{
		Name: "job", Group: "g1", Timeout: new(10),
	})

	group, timeout, script := synced.Group, 10, json.RawMessage(" "+string(synced.Script))
	env := map[string]string{}
	updated, err := svc.UpdateTask(context.Background(), "org-1", synced.ID, UpdateTaskInput{
		Group: &group, Timeout: &timeout, Script: &script, Env: &env,
		Distribution: &synced.Distribution, Enabled: &synced.Enabled,
	})
	if err != nil {
		t.Fatalf("UpdateTask: %v", err)
	}
	if len(updated.Task.OverriddenFields) != 0 {
		t.Fatalf("unchanged save recorded overrides: %v", updated.Task.OverriddenFields)
	}

	updated, err = svc.UpdateTask(context.Background(), "org-1", synced.ID, UpdateTaskInput{
		Timeout: &timeout, Clear: []string{"timeout", "retentionRuns"},
	})
	if err != nil {
		t.Fatalf("UpdateTask clear: %v", err)
	}
	if updated.Task.Timeout != nil {
		t.Fatalf("Timeout = %v, want cleared", *updated.Task.Timeout)
	}
	if want := []string{overrideTimeout}; !reflect.DeepEqual(updated.Task.OverriddenFields, want) {
		t.Fatalf("OverriddenFields = %v, want %v", updated.Task.OverriddenFields, want)
	}
}

// TestUpdateTaskNoOverridesOnStationAuthoredTask asserts a station-authored task
// (Sync == nil) never accrues override markers: it has no TOML to diverge from.
func TestUpdateTaskNoOverridesOnStationAuthoredTask(t *testing.T) {
	svc, repo, _ := newService()
	seedRunner(t, repo, "org-1", "runner-a")

	created, err := createOne(svc, context.Background(), "org-1", CreateTaskInput{
		RunnerIDs: []string{"runner-a"}, Name: "station-job", Kind: domain.KindTask,
	})
	if err != nil {
		t.Fatalf("CreateTask: %v", err)
	}
	timeout := 42
	updated, err := svc.UpdateTask(context.Background(), "org-1", created.Task.ID, UpdateTaskInput{
		Timeout: &timeout,
	})
	if err != nil {
		t.Fatalf("UpdateTask: %v", err)
	}
	if len(updated.Task.OverriddenFields) != 0 {
		t.Fatalf("station-authored task accrued overrides: %v", updated.Task.OverriddenFields)
	}
}

// TestSyncKeepsOverriddenFieldOverlaysRest is the headline guarantee: a synced
// field the operator edited stays sticky across re-sync, while every other field
// still tracks the daemon's TOML.
func TestSyncKeepsOverriddenFieldOverlaysRest(t *testing.T) {
	svc, repo, _ := newService()
	seedRunner(t, repo, "org-1", "runner-a")

	synced := syncOne(t, svc, "org-1", "runner-a", "v1", SyncTaskInput{
		Name: "job", Group: "g1", Timeout: new(10),
	})

	timeout := 99
	if _, err := svc.UpdateTask(context.Background(), "org-1", synced.ID, UpdateTaskInput{
		Timeout: &timeout,
	}); err != nil {
		t.Fatalf("UpdateTask: %v", err)
	}

	// Re-sync with new TOML values for both the overridden field and a free one.
	after := syncOne(t, svc, "org-1", "runner-a", "v2", SyncTaskInput{
		Name: "job", Group: "g2", Timeout: new(20),
	})

	if after.Timeout == nil || *after.Timeout != 99 {
		t.Errorf("overridden timeout = %v, want sticky 99", after.Timeout)
	}
	if after.Group != "g2" {
		t.Errorf("non-overridden group = %q, want re-overlaid g2", after.Group)
	}
}

// TestClearTaskOverridesRevertsField asserts clearing a marker lets the next
// sync re-overlay that field from TOML, and an empty list reverts everything.
func TestClearTaskOverridesRevertsField(t *testing.T) {
	svc, repo, _ := newService()
	seedRunner(t, repo, "org-1", "runner-a")

	synced := syncOne(t, svc, "org-1", "runner-a", "v1", SyncTaskInput{
		Name: "job", Group: "g1", Timeout: new(10),
	})
	timeout := 99
	group := "ops-group"
	if _, err := svc.UpdateTask(context.Background(), "org-1", synced.ID, UpdateTaskInput{
		Timeout: &timeout, Group: &group,
	}); err != nil {
		t.Fatalf("UpdateTask: %v", err)
	}

	// Clear just "timeout"; "group" stays sticky.
	cleared, err := svc.ClearTaskOverrides(context.Background(), "org-1", synced.ID, []string{overrideTimeout})
	if err != nil {
		t.Fatalf("ClearTaskOverrides: %v", err)
	}
	if hasOverride(cleared.Task, overrideTimeout) {
		t.Fatalf("timeout override should be gone, have %v", cleared.Task.OverriddenFields)
	}
	if !hasOverride(cleared.Task, overrideGroup) {
		t.Fatalf("group override should remain, have %v", cleared.Task.OverriddenFields)
	}

	after := syncOne(t, svc, "org-1", "runner-a", "v2", SyncTaskInput{
		Name: "job", Group: "g2", Timeout: new(20),
	})
	if after.Timeout == nil || *after.Timeout != 20 {
		t.Errorf("cleared timeout = %v, want re-overlaid 20", after.Timeout)
	}
	if after.Group != "ops-group" {
		t.Errorf("still-overridden group = %q, want sticky ops-group", after.Group)
	}

	// Clear everything → next sync reverts the remaining field too.
	if _, err := svc.ClearTaskOverrides(context.Background(), "org-1", synced.ID, nil); err != nil {
		t.Fatalf("ClearTaskOverrides(all): %v", err)
	}
	final := syncOne(t, svc, "org-1", "runner-a", "v3", SyncTaskInput{
		Name: "job", Group: "g3", Timeout: new(30),
	})
	if final.Group != "g3" {
		t.Errorf("after clear-all, group = %q, want g3", final.Group)
	}
	if len(final.OverriddenFields) != 0 {
		t.Errorf("after clear-all, overrides = %v, want none", final.OverriddenFields)
	}
}

// TestScriptOverrideStickyThenReverts covers the special script field: an
// overridden command stays the operator's resolved def across re-sync (so
// dispatch runs it directly), while ResolvedScript always tracks the daemon's
// current def; clearing reverts Script to the config reference.
func TestScriptOverrideStickyThenReverts(t *testing.T) {
	svc, repo, _ := newService()
	seedRunner(t, repo, "org-1", "runner-a")

	resolvedV1 := json.RawMessage(`{"type":"shell","script":"echo v1"}`)
	synced := syncOne(t, svc, "org-1", "runner-a", "v1", SyncTaskInput{
		Name: "job", Script: resolvedV1,
	})
	configRef := string(configScript("job"))
	if string(synced.Script) != configRef {
		t.Fatalf("initial Script = %s, want config ref %s", synced.Script, configRef)
	}

	custom := json.RawMessage(`{"type":"shell","script":"echo operator"}`)
	if _, err := svc.UpdateTask(context.Background(), "org-1", synced.ID, UpdateTaskInput{
		Script: &custom,
	}); err != nil {
		t.Fatalf("UpdateTask: %v", err)
	}

	resolvedV2 := json.RawMessage(`{"type":"container","baseImage":"alpine","script":"echo v2"}`)
	after := syncOne(t, svc, "org-1", "runner-a", "v2", SyncTaskInput{
		Name: "job", Script: resolvedV2,
	})
	if string(after.Script) != string(custom) {
		t.Errorf("overridden Script = %s, want sticky operator def %s", after.Script, custom)
	}
	if string(after.ResolvedScript) != string(resolvedV2) {
		t.Errorf("ResolvedScript = %s, want refreshed %s", after.ResolvedScript, resolvedV2)
	}

	if _, err := svc.ClearTaskOverrides(context.Background(), "org-1", synced.ID, []string{overrideScript}); err != nil {
		t.Fatalf("ClearTaskOverrides: %v", err)
	}
	resolvedV3 := json.RawMessage(`{"type":"shell","script":"echo v3"}`)
	reverted := syncOne(t, svc, "org-1", "runner-a", "v3", SyncTaskInput{
		Name: "job", Script: resolvedV3,
	})
	if string(reverted.Script) != configRef {
		t.Errorf("after clear, Script = %s, want config ref %s", reverted.Script, configRef)
	}
}

// TestReapplyTOMLSyncedServiceAddressesByName asserts a TOML-synced service
// (Sync != nil) is addressed by its bare name on reconnect and gets an explicit
// control reassert (so a sticky stop/start survives a daemon bounce). The script
// is omitted: the daemon keeps its TOML command.
func TestReapplyTOMLSyncedServiceAddressesByName(t *testing.T) {
	svc, repo, pub, status := newServiceWithCapture()
	seedRunner(t, repo, "org-1", "runner-a")

	autostart := true
	syncOne(t, svc, "org-1", "runner-a", "v1", SyncTaskInput{
		Name: "web", Kind: domain.KindService, Instances: new(2), Autostart: &autostart,
		Script: serviceScript(),
	})
	pub.Reset()

	if err := svc.ReapplyServices(context.Background(), "org-1", "runner-a", "c-1"); err != nil {
		t.Fatalf("ReapplyServices: %v", err)
	}

	applies := applies(pub)
	if len(applies) != 1 {
		t.Fatalf("apply cmds = %d, want 1: %+v", len(applies), applies)
	}
	if applies[0].Service != (domain.ServiceRef{TaskName: "web"}) {
		t.Errorf("apply addressed by %+v, want taskName web", applies[0].Service)
	}
	if len(applies[0].Script) != 0 {
		t.Errorf("TOML-synced service apply must omit script, got %s", applies[0].Script)
	}
	if !applies[0].Running {
		t.Errorf("desired=running service must re-apply as running")
	}
	if controls := controls(pub); len(controls) != 0 {
		t.Errorf("the apply carries the state; controls = %+v", controls)
	}

	// Status snapshot is keyed by the same bare name; GetServiceStatus restamps
	// the station ULID for the dashboard.
	id := mustTaskID(t, svc, "org-1", "runner-a", "web")
	status.statuses["org-1|runner-a|"+domain.ServiceRef{TaskName: "web"}.Key()] = domain.ServiceStatus{
		TaskID: domain.ServiceRef{TaskName: "web"}.Key(), State: domain.ServiceStateRunning, DesiredInstances: 2, RunningInstances: 2,
	}
	got, ok, err := svc.GetServiceStatus(context.Background(), "org-1", id)
	if err != nil || !ok {
		t.Fatalf("GetServiceStatus ok=%v err=%v", ok, err)
	}
	if got.TaskID != id {
		t.Errorf("status TaskID = %q, want restamped station ULID %q", got.TaskID, id)
	}
}

// A daemon that predates service sync sends no kind; the row must still read
// as a plain task, or the dashboard's PATCH (kind=task|service) rejects it.
func TestSyncWithoutKindStoresPlainTask(t *testing.T) {
	svc, repo, _ := newService()
	seedRunner(t, repo, "org-1", "runner-a")
	if got := syncOne(t, svc, "org-1", "runner-a", "v1", SyncTaskInput{Name: "job"}); got.Kind != domain.KindTask {
		t.Fatalf("Kind = %q, want %q", got.Kind, domain.KindTask)
	}
}

// TestParameterOverridesFollowTheScript: a TOML task running its TOML's
// command takes the TOML's parameters only (the daemon runs its own task), so
// they change with a script override and go back with it.
func TestParameterOverridesFollowTheScript(t *testing.T) {
	svc, repo, _ := newService()
	seedRunner(t, repo, "org-1", "runner-a")
	ctx := context.Background()
	toml := domain.InputDefinition{"target": {Kind: domain.TaskParamArg, Type: domain.TaskParamTypeString}}
	if _, err := svc.SyncRunnerTasks(ctx, "org-1", "runner-a", SyncRunnerTasksInput{
		SyncID: "v1", Tasks: []SyncTaskInput{{Name: "job", InputDefinition: toml}, {Name: "bare"}},
	}); err != nil {
		t.Fatalf("sync: %v", err)
	}
	job := mustTaskID(t, svc, "org-1", "runner-a", "job")

	// The dashboard sends the whole form: unchanged and empty pin nothing.
	for name, def := range map[string]domain.InputDefinition{"job": toml, "bare": {}} {
		got, err := svc.UpdateTask(ctx, "org-1", mustTaskID(t, svc, "org-1", "runner-a", name), UpdateTaskInput{InputDefinition: &def})
		if err != nil || len(got.Task.OverriddenFields) != 0 {
			t.Fatalf("%s: unchanged params: overrides %v, err %v", name, got.Task.OverriddenFields, err)
		}
	}

	own := domain.InputDefinition{"--level": {Kind: domain.TaskParamOption}}
	if _, err := svc.UpdateTask(ctx, "org-1", job, UpdateTaskInput{InputDefinition: &own}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("params without a script override: err = %v, want ErrInvalid", err)
	}

	script := json.RawMessage(`{"type":"shell","script":"echo"}`)
	got, err := svc.UpdateTask(ctx, "org-1", job, UpdateTaskInput{Script: &script, InputDefinition: &own})
	if err != nil {
		t.Fatalf("params with a script override: %v", err)
	}
	if want := []string{overrideInputDefinition, overrideScript}; !reflect.DeepEqual(got.Task.OverriddenFields, want) {
		t.Fatalf("OverriddenFields = %v, want %v", got.Task.OverriddenFields, want)
	}

	got, err = svc.ClearTaskOverrides(ctx, "org-1", job, []string{overrideScript})
	if err != nil {
		t.Fatalf("ClearTaskOverrides: %v", err)
	}
	if len(got.Task.OverriddenFields) != 0 || !reflect.DeepEqual(got.Task.InputDefinition, toml) {
		t.Fatalf("after the script reset: overrides %v, params %+v", got.Task.OverriddenFields, got.Task.InputDefinition)
	}
}

// Daemons have warn_after but older ones don't sync it: a warnAfter set here
// survives their syncs, and only a synced one is offered as the value a reset
// returns to.
func TestWarnAfterOverride(t *testing.T) {
	svc, repo, _ := newService()
	seedRunner(t, repo, "org-1", "runner-a")
	synced := syncOne(t, svc, "org-1", "runner-a", "v1", SyncTaskInput{Name: "job"})
	if _, err := svc.UpdateTask(context.Background(), "org-1", synced.ID, UpdateTaskInput{WarnAfter: new(60)}); err != nil {
		t.Fatal(err)
	}
	after := syncOne(t, svc, "org-1", "runner-a", "v2", SyncTaskInput{Name: "job", Group: "g"})
	if after.WarnAfter == nil || *after.WarnAfter != 60 || !hasOverride(after, overrideWarnAfter) {
		t.Fatalf("warnAfter = %v, overrides %v; want sticky 60", after.WarnAfter, after.OverriddenFields)
	}
	if v, ok := TOMLValues(after)[overrideWarnAfter]; ok {
		t.Errorf("offers %v as runwisp.toml's value, which no sync reported", v)
	}
	after = syncOne(t, svc, "org-1", "runner-a", "v3", SyncTaskInput{Name: "job", WarnAfter: new(30)})
	if v, ok := TOMLValues(after)[overrideWarnAfter].(*int); !ok || *v != 30 {
		t.Errorf("runwisp.toml's value = %v, want 30", v)
	}
	cleared, err := svc.ClearTaskOverrides(context.Background(), "org-1", synced.ID, []string{overrideWarnAfter})
	if err != nil || cleared.Task.WarnAfter == nil || *cleared.Task.WarnAfter != 30 {
		t.Errorf("after reset warnAfter = %v, %v; want 30", cleared.Task.WarnAfter, err)
	}
}
