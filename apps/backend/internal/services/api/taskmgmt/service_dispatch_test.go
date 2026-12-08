package taskmgmt

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"testing"

	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/msg"
	"github.com/runwisp/station-backend/internal/platform/memstate"
	"github.com/runwisp/station-backend/internal/platform/timex"
)

// capturePublisher records every published payload (not just ScheduleEvent like
// recordingPublisher) so the service-command tests can assert on the apply /
// control commands.
type capturePublisher struct {
	mu    sync.Mutex
	calls []captured
}

type captured struct {
	topic   string
	payload any
}

func (p *capturePublisher) Publish(_ context.Context, topic string, payload any) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.calls = append(p.calls, captured{topic, payload})
	return nil
}

func (p *capturePublisher) applies() []msg.ServiceApplyCmd {
	p.mu.Lock()
	defer p.mu.Unlock()
	var out []msg.ServiceApplyCmd
	for _, c := range p.calls {
		if cmd, ok := c.payload.(msg.ServiceCmd); ok && cmd.Apply != nil {
			out = append(out, *cmd.Apply)
		}
	}
	return out
}

func (p *capturePublisher) controls() []msg.ServiceControlCmd {
	p.mu.Lock()
	defer p.mu.Unlock()
	var out []msg.ServiceControlCmd
	for _, c := range p.calls {
		if cmd, ok := c.payload.(msg.ServiceCmd); ok && cmd.Control != nil {
			out = append(out, *cmd.Control)
		}
	}
	return out
}

// fakeStatusReader is an in-memory core.ServiceStatusReader.
type fakeStatusReader struct {
	statuses map[string]domain.ServiceStatus // key: orgID|runnerID|taskID
}

func (f *fakeStatusReader) GetServiceStatus(_ context.Context, orgID, runnerID, taskID string) (domain.ServiceStatus, bool, error) {
	st, ok := f.statuses[orgID+"|"+runnerID+"|"+taskID]
	return st, ok, nil
}

func newServiceWithCapture() (*Service, *fakeRepoFor, *capturePublisher, *fakeStatusReader) {
	repo := newFakeRepoFor()
	pub := &capturePublisher{}
	status := &fakeStatusReader{statuses: map[string]domain.ServiceStatus{}}
	return New(repo, pub, memstate.NewWakeIndex(), status, timex.System(), nil), repo, pub, status
}

func serviceScript() json.RawMessage {
	return json.RawMessage(`{"type":"shell","script":"sleep 1"}`)
}

func TestCreateServiceTaskPublishesApplyWithAutostart(t *testing.T) {
	svc, repo, pub, _ := newServiceWithCapture()
	seedRunner(t, repo, "org-1", "runner-a")
	insts := 2
	out, err := createOne(svc, context.Background(), "org-1", CreateTaskInput{
		RunnerIDs: []string{"runner-a"},
		Name:      "svc",
		Kind:      domain.KindService,
		Instances: &insts,
		Autostart: true,
		Script:    serviceScript(),
	})
	if err != nil {
		t.Fatal(err)
	}
	applies := pub.applies()
	if len(applies) != 1 {
		t.Fatalf("apply cmds = %d, want 1", len(applies))
	}
	a := applies[0]
	if a.Service.TaskID != out.Task.ID || a.RunnerID != "runner-a" || a.Instances != 2 {
		t.Errorf("apply = %+v", a)
	}
	if !a.Running {
		t.Errorf("create must honor Autostart=true, got false")
	}
}

func TestCreateServiceTaskAutostartFalseNotForced(t *testing.T) {
	svc, repo, pub, _ := newServiceWithCapture()
	seedRunner(t, repo, "org-1", "runner-a")
	insts := 1
	if _, err := createOne(svc, context.Background(), "org-1", CreateTaskInput{
		RunnerIDs: []string{"runner-a"}, Name: "svc", Kind: domain.KindService, Instances: &insts,
		Autostart: false, Script: serviceScript(),
	}); err != nil {
		t.Fatal(err)
	}
	applies := pub.applies()
	if len(applies) != 1 || applies[0].Running {
		t.Fatalf("autostart must stay false on create, got %+v", applies)
	}
}

func TestCreateNonServiceTaskPublishesNoApply(t *testing.T) {
	svc, repo, pub, _ := newServiceWithCapture()
	seedRunner(t, repo, "org-1", "runner-a")
	if _, err := createOne(svc, context.Background(), "org-1", CreateTaskInput{
		RunnerIDs: []string{"runner-a"}, Name: "plain", Kind: domain.KindTask,
	}); err != nil {
		t.Fatal(err)
	}
	if applies := pub.applies(); len(applies) != 0 {
		t.Fatalf("plain task must not publish service:apply, got %+v", applies)
	}
}

func TestUpdateServiceTaskKeepsOperatorStop(t *testing.T) {
	svc, repo, pub, _ := newServiceWithCapture()
	seedRunner(t, repo, "org-1", "runner-a")
	insts := 1
	created, err := createOne(svc, context.Background(), "org-1", CreateTaskInput{
		RunnerIDs: []string{"runner-a"}, Name: "svc", Kind: domain.KindService, Instances: &insts,
		Autostart: true, Script: serviceScript(),
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.ControlService(context.Background(), "org-1", created.Task.ID, "stop"); err != nil {
		t.Fatal(err)
	}
	pub.calls = nil
	newInsts := 3
	if _, err := svc.UpdateTask(context.Background(), "org-1", created.Task.ID, UpdateTaskInput{
		Instances: &newInsts,
	}); err != nil {
		t.Fatal(err)
	}
	applies := pub.applies()
	if len(applies) != 1 {
		t.Fatalf("apply cmds = %d, want 1", len(applies))
	}
	// An update must never restart an operator-stopped service.
	if applies[0].Running {
		t.Errorf("update of a stopped service must re-apply it stopped")
	}
	if applies[0].Instances != 3 {
		t.Errorf("instances = %d, want 3", applies[0].Instances)
	}
}

func TestDeleteServiceTaskPublishesRemove(t *testing.T) {
	svc, repo, pub, _ := newServiceWithCapture()
	seedRunner(t, repo, "org-1", "runner-a")
	insts := 1
	created, err := createOne(svc, context.Background(), "org-1", CreateTaskInput{
		RunnerIDs: []string{"runner-a"}, Name: "svc", Kind: domain.KindService, Instances: &insts,
		Script: serviceScript(),
	})
	if err != nil {
		t.Fatal(err)
	}
	pub.calls = nil
	if err := svc.DeleteTask(context.Background(), "org-1", created.Task.ID); err != nil {
		t.Fatal(err)
	}
	controls := pub.controls()
	if len(controls) != 1 {
		t.Fatalf("control cmds = %d, want 1", len(controls))
	}
	if controls[0].Action != "remove" || controls[0].Service.TaskID != created.Task.ID {
		t.Errorf("delete must emit remove for the task, got %+v", controls[0])
	}
}

// A daemon offline when its service was deleted keeps running it. Its next
// hello lists it, and only that connection is told to remove it; the services
// the station still has are left alone, and the delete leaves the runner's
// catalog hash known (declared services are not catalog).
func TestRemoveDroppedServicesRemovesServiceDeletedWhileDaemonAway(t *testing.T) {
	ctx := context.Background()
	svc, repo, pub, _ := newServiceWithCapture()
	seedRunner(t, repo, "org-1", "runner-a")
	insts := 1
	create := func(name string) string {
		created, err := createOne(svc, ctx, "org-1", CreateTaskInput{
			RunnerIDs: []string{"runner-a"}, Name: name, Kind: domain.KindService, Instances: &insts,
			Script: serviceScript(),
		})
		if err != nil {
			t.Fatal(err)
		}
		return created.Task.ID
	}
	gone, kept := create("gone"), create("kept")
	if _, err := svc.SyncRunnerTasks(ctx, "org-1", "runner-a", SyncRunnerTasksInput{SyncID: "h1", Tasks: []SyncTaskInput{}}); err != nil {
		t.Fatal(err)
	}
	if err := svc.DeleteTask(ctx, "org-1", gone); err != nil {
		t.Fatal(err)
	}
	if known, _ := svc.TasksHashKnown(ctx, "org-1", "runner-a", "h1"); !known {
		t.Fatal("deleting a service must not cost the runner a sync")
	}
	pub.calls = nil
	if err := svc.RemoveDroppedServices(ctx, "org-1", "runner-a", "c-2", []string{gone, kept}); err != nil {
		t.Fatal(err)
	}
	controls := pub.controls()
	if len(controls) != 1 || controls[0].Action != "remove" || controls[0].Service.TaskID != gone ||
		controls[0].RunnerID != "runner-a" || controls[0].ConnectionID != "c-2" {
		t.Fatalf("controls = %+v, want one remove of %s on c-2", controls, gone)
	}
}

// TestDeleteServiceGatedBySync asserts the delete gate applies to a TOML-synced
// service (daemon-owned, Sync != nil, not stale): deleting it station-side while it
// is still in the runner's TOML would orphan the live process (and the daemon
// would just recreate it on the next sync) so it is refused until the operator
// undeploys it on the runner (it then drops out_of_sync and becomes deletable).
// A station-declared service is station-authored (Sync == nil) and stays deletable
// regardless (covered by TestDeleteServiceTaskPublishesRemove).
func TestDeleteServiceGatedBySync(t *testing.T) {
	svc, repo, _, _ := newServiceWithCapture()
	seedRunner(t, repo, "org-1", "runner-a")
	insts := 1

	// The daemon syncs up a TOML service by its bare name → Sync != nil.
	if _, err := svc.SyncRunnerTasks(context.Background(), "org-1", "runner-a", SyncRunnerTasksInput{
		SyncID: "sync-1",
		Tasks:  []SyncTaskInput{{Name: "svc", Kind: domain.KindService, Instances: &insts, Script: serviceScript()}},
	}); err != nil {
		t.Fatalf("syncing service: %v", err)
	}
	store, _, _ := repo.Open(context.Background(), "org-1")
	synced, err := store.(*fakeRepo).GetTaskByRunnerName(context.Background(), "runner-a", "svc")
	if err != nil {
		t.Fatalf("GetTaskByRunnerName: %v", err)
	}
	svcID := synced.ID

	if err := svc.DeleteTask(context.Background(), "org-1", svcID); !errors.Is(err, ErrTaskInSync) {
		t.Fatalf("DeleteTask = %v, want ErrTaskInSync", err)
	}

	// Daemon drops it (undeployed on the runner) → out_of_sync → delete now allowed.
	if _, err := svc.SyncRunnerTasks(context.Background(), "org-1", "runner-a", SyncRunnerTasksInput{
		SyncID: "sync-2",
		Tasks:  []SyncTaskInput{},
	}); err != nil {
		t.Fatalf("dropping sync: %v", err)
	}
	if err := svc.DeleteTask(context.Background(), "org-1", svcID); err != nil {
		t.Fatalf("DeleteTask after drop = %v, want nil", err)
	}
}

// A runwisp.toml service the daemon's last sync dropped is trashed: the
// daemon no longer has it, so a reconnect neither applies nor stops it.
func TestReapplyServicesSkipsTrashed(t *testing.T) {
	svc, repo, pub, _ := newServiceWithCapture()
	seedRunner(t, repo, "org-1", "runner-a")
	insts := 1
	ctx := context.Background()
	for i, tasks := range [][]SyncTaskInput{
		{{Name: "svc", Kind: domain.KindService, Instances: &insts, Script: serviceScript()}},
		{},
	} {
		if _, err := svc.SyncRunnerTasks(ctx, "org-1", "runner-a", SyncRunnerTasksInput{SyncID: string(rune('a' + i)), Tasks: tasks}); err != nil {
			t.Fatalf("sync %d: %v", i, err)
		}
	}
	pub.calls = nil
	if err := svc.ReapplyServices(ctx, "org-1", "runner-a", "c-new"); err != nil {
		t.Fatal(err)
	}
	if len(pub.applies()) != 0 || len(pub.controls()) != 0 {
		t.Fatalf("reapply of a trashed service: applies %+v, controls %+v", pub.applies(), pub.controls())
	}
}

// A station-declared service that a runwisp.toml service of its name adopts
// is the daemon's by name from then on: its daemons are told to remove the
// old declaration (by ID), and a hello still listing that ID gets it
// removed too.
func TestAdoptedDeclaredServiceRemovedByID(t *testing.T) {
	ctx := context.Background()
	svc, repo, pub, _ := newServiceWithCapture()
	seedRunner(t, repo, "org-1", "runner-a")
	insts := 1
	created, err := createOne(svc, ctx, "org-1", CreateTaskInput{
		RunnerIDs: []string{"runner-a"}, Name: "web", Kind: domain.KindService, Instances: &insts, Script: serviceScript(),
	})
	if err != nil {
		t.Fatal(err)
	}
	id := created.Task.ID
	pub.calls = nil
	if _, err := svc.SyncRunnerTasks(ctx, "org-1", "runner-a", SyncRunnerTasksInput{
		SyncID: "h1", Tasks: []SyncTaskInput{{Name: "web", Kind: domain.KindService, Instances: &insts, Script: serviceScript()}},
	}); err != nil {
		t.Fatal(err)
	}
	if c := pub.controls(); len(c) != 1 || c[0].Action != "remove" || c[0].Service != (domain.ServiceRef{TaskID: id}) {
		t.Fatalf("controls after adoption = %+v, want a remove of %s", c, id)
	}
	pub.calls = nil
	if err := svc.RemoveDroppedServices(ctx, "org-1", "runner-a", "c-2", []string{id}); err != nil {
		t.Fatal(err)
	}
	if c := pub.controls(); len(c) != 1 || c[0].Action != "remove" || c[0].Service.TaskID != id {
		t.Fatalf("controls for a held adopted ID = %+v, want its remove", c)
	}
}

// A service's restart policy goes out only when the station owns it: a TOML
// service's override, or a declared service's policy other than the never
// every task is created with. Otherwise the daemon's default holds.
func TestServiceApplyRestartPolicy(t *testing.T) {
	svc, _, pub, _ := newServiceWithCapture()
	sync := "h1"
	for _, tc := range []struct {
		task domain.Task
		want string
	}{
		{domain.Task{RestartPolicy: domain.RestartOnFailure}, "on-failure"},
		{domain.Task{RestartPolicy: domain.RestartNever}, ""},
		{domain.Task{RestartPolicy: domain.RestartOnFailure, Sync: &sync}, ""},
		{domain.Task{RestartPolicy: domain.RestartNever, Sync: &sync, OverriddenFields: []string{overrideRestartPolicy}}, "never"},
	} {
		pub.calls = nil
		tc.task.ID, tc.task.Name, tc.task.RunnerID, tc.task.Kind = "t-1", "web", "runner-a", domain.KindService
		svc.publishServiceApply(context.Background(), "org-1", tc.task)
		if a := pub.applies(); len(a) != 1 || a[0].RestartPolicy != tc.want {
			t.Errorf("%+v: applies %+v, want restartPolicy %q", tc.task, a, tc.want)
		}
	}
}

// A service's apply carries its runner's variables under its own env, on
// create and on a reapply.
func TestServiceApplyCarriesRunnerEnv(t *testing.T) {
	svc, repo, pub, _ := newServiceWithCapture()
	r, _, _ := repo.Open(context.Background(), "org-1")
	r.(*fakeRepo).s.runners["runner-a"] = domain.Runner{ID: "runner-a", Enabled: true, Env: map[string]string{"DOMAIN": "a.example", "A": "runner"}}
	if _, err := createOne(svc, context.Background(), "org-1", CreateTaskInput{
		RunnerIDs: []string{"runner-a"}, Name: "svc", Kind: domain.KindService, Autostart: true,
		Script: serviceScript(), Env: map[string]string{"A": "task"},
	}); err != nil {
		t.Fatal(err)
	}
	if err := svc.ReapplyServices(context.Background(), "org-1", "runner-a", ""); err != nil {
		t.Fatal(err)
	}
	applies := pub.applies()
	if len(applies) != 2 {
		t.Fatalf("apply cmds = %d, want 2", len(applies))
	}
	for _, a := range applies {
		if a.Env["DOMAIN"] != "a.example" || a.Env["A"] != "task" {
			t.Errorf("apply env = %v, want the runner's DOMAIN and the task's A", a.Env)
		}
	}
}
