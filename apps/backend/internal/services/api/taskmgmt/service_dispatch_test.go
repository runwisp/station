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
		if cmd, ok := c.payload.(msg.ServiceApplyCmd); ok {
			out = append(out, cmd)
		}
	}
	return out
}

func (p *capturePublisher) controls() []msg.ServiceControlCmd {
	p.mu.Lock()
	defer p.mu.Unlock()
	var out []msg.ServiceControlCmd
	for _, c := range p.calls {
		if cmd, ok := c.payload.(msg.ServiceControlCmd); ok {
			out = append(out, cmd)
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
	out, err := svc.CreateTask(context.Background(), "org-1", CreateTaskInput{
		RunnerID:  "runner-a",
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
	if _, err := svc.CreateTask(context.Background(), "org-1", CreateTaskInput{
		RunnerID: "runner-a", Name: "svc", Kind: domain.KindService, Instances: &insts,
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
	if _, err := svc.CreateTask(context.Background(), "org-1", CreateTaskInput{
		RunnerID: "runner-a", Name: "plain", Kind: domain.KindTask,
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
	created, err := svc.CreateTask(context.Background(), "org-1", CreateTaskInput{
		RunnerID: "runner-a", Name: "svc", Kind: domain.KindService, Instances: &insts,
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
	created, err := svc.CreateTask(context.Background(), "org-1", CreateTaskInput{
		RunnerID: "runner-a", Name: "svc", Kind: domain.KindService, Instances: &insts,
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
// connect must sync (the delete forgot the catalog hash), and that sync tells
// it to remove the service, without recording the hash until it has.
func TestSyncRemovesServiceDeletedWhileDaemonAway(t *testing.T) {
	ctx := context.Background()
	svc, repo, pub, _ := newServiceWithCapture()
	seedRunner(t, repo, "org-1", "runner-a")
	insts := 1
	created, err := svc.CreateTask(ctx, "org-1", CreateTaskInput{
		RunnerID: "runner-a", Name: "svc", Kind: domain.KindService, Instances: &insts,
		Script: serviceScript(),
	})
	if err != nil {
		t.Fatal(err)
	}
	daemonCatalog := SyncRunnerTasksInput{SyncID: "h1", Tasks: []SyncTaskInput{}, StationServices: []string{created.Task.ID}}
	if _, err := svc.SyncRunnerTasks(ctx, "org-1", "runner-a", daemonCatalog); err != nil {
		t.Fatal(err)
	}
	if known, _ := svc.TasksHashKnown(ctx, "org-1", "runner-a", "h1"); !known {
		t.Fatal("hash of a clean catalog must be recorded")
	}
	if err := svc.DeleteTask(ctx, "org-1", created.Task.ID); err != nil {
		t.Fatal(err)
	}
	if known, _ := svc.TasksHashKnown(ctx, "org-1", "runner-a", "h1"); known {
		t.Fatal("deleting a service must forget the runner's catalog hash")
	}
	pub.calls = nil
	if _, err := svc.SyncRunnerTasks(ctx, "org-1", "runner-a", daemonCatalog); err != nil {
		t.Fatal(err)
	}
	controls := pub.controls()
	if len(controls) != 1 || controls[0].Action != "remove" || controls[0].Service.TaskID != created.Task.ID || controls[0].RunnerID != "runner-a" {
		t.Fatalf("controls = %+v, want one remove of %s", controls, created.Task.ID)
	}
	if known, _ := svc.TasksHashKnown(ctx, "org-1", "runner-a", "h1"); known {
		t.Fatal("a catalog still running a deleted service must not be recorded")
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
