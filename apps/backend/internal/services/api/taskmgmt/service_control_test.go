package taskmgmt

import (
	"context"
	"errors"
	"testing"

	"github.com/runwisp/station-backend/internal/domain"
)

func TestControlServiceValidatesActionAndKind(t *testing.T) {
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
	plain, err := createOne(svc, context.Background(), "org-1", CreateTaskInput{
		RunnerIDs: []string{"runner-a"}, Name: "plain", Kind: domain.KindTask,
	})
	if err != nil {
		t.Fatal(err)
	}
	pub.Reset()

	// Unknown action → ErrInvalidService.
	if _, err := svc.ControlService(context.Background(), "org-1", created.Task.ID, "pause"); !errors.Is(err, ErrInvalidService) {
		t.Fatalf("unknown action err = %v, want ErrInvalidService", err)
	}
	// Non-service task → ErrInvalidService.
	if _, err := svc.ControlService(context.Background(), "org-1", plain.Task.ID, "stop"); !errors.Is(err, ErrInvalidService) {
		t.Fatalf("non-service err = %v, want ErrInvalidService", err)
	}
	// Missing task → ErrTaskNotFound.
	if _, err := svc.ControlService(context.Background(), "org-1", "nope", "stop"); !errors.Is(err, ErrTaskNotFound) {
		t.Fatalf("missing task err = %v, want ErrTaskNotFound", err)
	}
	if controls := controls(pub); len(controls) != 0 {
		t.Fatalf("no control should publish on validation failure, got %+v", controls)
	}

	// Valid action → returns the command for the caller to send.
	cmd, err := svc.ControlService(context.Background(), "org-1", created.Task.ID, "restart")
	if err != nil {
		t.Fatal(err)
	}
	if cmd.RunnerID != "runner-a" || cmd.Action != "restart" || cmd.Service.TaskID != created.Task.ID {
		t.Errorf("cmd = %+v, want a restart for runner-a", cmd)
	}
}

// TestControlServicePersistsDesiredState checks that start/stop/restart write
// the persisted desired-state (the manual-stop-survives-restart contract),
// and that an autostart service is born running.
func TestControlServicePersistsDesiredState(t *testing.T) {
	svc, repo, _, _ := newServiceWithCapture()
	seedRunner(t, repo, "org-1", "runner-a")
	insts := 1
	created, err := createOne(svc, context.Background(), "org-1", CreateTaskInput{
		RunnerIDs: []string{"runner-a"}, Name: "svc", Kind: domain.KindService, Instances: &insts,
		Autostart: true, Script: serviceScript(),
	})
	if err != nil {
		t.Fatal(err)
	}

	desiredState := func() domain.ServiceDesiredState {
		t.Helper()
		got, gErr := svc.GetTask(context.Background(), "org-1", created.Task.ID)
		if gErr != nil {
			t.Fatalf("read task: %v", gErr)
		}
		return got.Task.DesiredState
	}

	// Autostart=true → born running.
	if ds := desiredState(); ds != domain.ServiceDesiredRunning {
		t.Fatalf("created autostart service desired = %q, want running", ds)
	}
	// stop → stopped (sticks across a reconnect via ReapplyServices).
	if _, err := svc.ControlService(context.Background(), "org-1", created.Task.ID, "stop"); err != nil {
		t.Fatal(err)
	}
	if ds := desiredState(); ds != domain.ServiceDesiredStopped {
		t.Fatalf("after stop desired = %q, want stopped", ds)
	}
	// start → running again.
	if _, err := svc.ControlService(context.Background(), "org-1", created.Task.ID, "start"); err != nil {
		t.Fatal(err)
	}
	if ds := desiredState(); ds != domain.ServiceDesiredRunning {
		t.Fatalf("after start desired = %q, want running", ds)
	}
	// restart leaves it running.
	if _, err := svc.ControlService(context.Background(), "org-1", created.Task.ID, "restart"); err != nil {
		t.Fatal(err)
	}
	if ds := desiredState(); ds != domain.ServiceDesiredRunning {
		t.Fatalf("after restart desired = %q, want running", ds)
	}
}

func TestGetServiceStatus(t *testing.T) {
	svc, repo, _, status := newServiceWithCapture()
	seedRunner(t, repo, "org-1", "runner-a")
	insts := 2
	created, err := createOne(svc, context.Background(), "org-1", CreateTaskInput{
		RunnerIDs: []string{"runner-a"}, Name: "svc", Kind: domain.KindService, Instances: &insts,
		Script: serviceScript(),
	})
	if err != nil {
		t.Fatal(err)
	}

	// No snapshot yet → ok=false.
	if _, ok, err := svc.GetServiceStatus(context.Background(), "org-1", created.Task.ID); err != nil || ok {
		t.Fatalf("expected ok=false with no snapshot, got ok=%v err=%v", ok, err)
	}

	// Seed a snapshot → returned.
	status.statuses["org-1|runner-a|"+domain.ServiceRef{TaskID: created.Task.ID}.Key()] = domain.ServiceStatus{
		TaskID: domain.ServiceRef{TaskID: created.Task.ID}.Key(), State: domain.ServiceStateRunning, DesiredInstances: 2, RunningInstances: 2,
	}
	got, ok, err := svc.GetServiceStatus(context.Background(), "org-1", created.Task.ID)
	if err != nil || !ok {
		t.Fatalf("expected snapshot, got ok=%v err=%v", ok, err)
	}
	if got.State != domain.ServiceStateRunning || got.RunningInstances != 2 {
		t.Errorf("status = %+v", got)
	}

	// Non-service task → ErrInvalidService.
	plain, _ := createOne(svc, context.Background(), "org-1", CreateTaskInput{RunnerIDs: []string{"runner-a"}, Name: "plain", Kind: domain.KindTask})
	if _, _, err := svc.GetServiceStatus(context.Background(), "org-1", plain.Task.ID); !errors.Is(err, ErrInvalidService) {
		t.Fatalf("non-service status err = %v, want ErrInvalidService", err)
	}
}

func TestReapplyServicesReassertsEnabledServicesOnly(t *testing.T) {
	svc, repo, pub, _ := newServiceWithCapture()
	seedRunner(t, repo, "org-1", "runner-a")
	insts := 1
	enabled := true
	disabled := false

	// An enabled, autostart (desired=running) service: re-applied with
	// autostart=true so it comes back up after a daemon bounce / on a new runner.
	runningTask, err := createOne(svc, context.Background(), "org-1", CreateTaskInput{
		RunnerIDs: []string{"runner-a"}, Name: "svc-on", Kind: domain.KindService, Instances: &insts,
		Autostart: true, Script: serviceScript(), Enabled: &enabled,
	})
	if err != nil {
		t.Fatal(err)
	}
	// An enabled, NON-autostart (desired=stopped) service: re-applied with
	// autostart=false so an operator's manual stop survives restart + reconnect.
	stoppedTask, err := createOne(svc, context.Background(), "org-1", CreateTaskInput{
		RunnerIDs: []string{"runner-a"}, Name: "svc-stopped", Kind: domain.KindService, Instances: &insts,
		Autostart: false, Script: serviceScript(), Enabled: &enabled,
	})
	if err != nil {
		t.Fatal(err)
	}
	// A disabled service, not re-applied, but told to stop.
	offTask, err := createOne(svc, context.Background(), "org-1", CreateTaskInput{
		RunnerIDs: []string{"runner-a"}, Name: "svc-off", Kind: domain.KindService, Instances: &insts,
		Script: serviceScript(), Enabled: &disabled,
	})
	if err != nil {
		t.Fatal(err)
	}
	// A plain task: should be skipped.
	if _, err := createOne(svc, context.Background(), "org-1", CreateTaskInput{
		RunnerIDs: []string{"runner-a"}, Name: "plain", Kind: domain.KindTask, Enabled: &enabled,
	}); err != nil {
		t.Fatal(err)
	}
	pub.Reset()

	if err := svc.ReapplyServices(context.Background(), "org-1", "runner-a", "c-new"); err != nil {
		t.Fatal(err)
	}
	applies := applies(pub)
	if len(applies) != 2 {
		t.Fatalf("reapply published %d, want 2 (enabled services only): %+v", len(applies), applies)
	}
	autostartByTask := map[string]bool{}
	for _, a := range applies {
		autostartByTask[a.Service.TaskID] = a.Running
		// Only the daemon that connected is re-declared to; the runner's
		// others already run their services.
		if a.ConnectionID != "c-new" {
			t.Errorf("apply for %s addressed %q, want the connecting daemon c-new", a.Service.TaskID, a.ConnectionID)
		}
	}
	if !autostartByTask[runningTask.Task.ID] {
		t.Errorf("desired=running service must re-apply with autostart=true")
	}
	if autostartByTask[stoppedTask.Task.ID] {
		t.Errorf("desired=stopped service must re-apply with autostart=false")
	}
	controls := controls(pub)
	if len(controls) != 1 || controls[0].Service.TaskID != offTask.Task.ID || controls[0].Action != "stop" || controls[0].ConnectionID != "c-new" {
		t.Errorf("controls = %+v, want one stop of the disabled service to c-new", controls)
	}
}

// Disabling a running service re-applies it stopped; enabling it applies it
// running again, since its desired state still is.
func TestDisablingServiceStopsIt(t *testing.T) {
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
	for _, enabled := range []bool{false, true} {
		pub.Reset()
		if _, err := svc.UpdateTask(context.Background(), "org-1", created.Task.ID, UpdateTaskInput{Enabled: &enabled}); err != nil {
			t.Fatal(err)
		}
		applies := applies(pub)
		if len(applies) != 1 || applies[0].Running != enabled || applies[0].Service.TaskID != created.Task.ID {
			t.Errorf("enabled=%v: applies = %+v", enabled, applies)
		}
		if !enabled {
			if _, err := svc.ControlService(context.Background(), "org-1", created.Task.ID, "start"); !errors.Is(err, ErrInvalidService) {
				t.Errorf("start of a disabled service: err = %v, want ErrInvalidService", err)
			}
		}
	}
}

// A control queues an apply carrying the new desired state, so an apply
// already queued for the runner (reapply, edit) cannot undo it.
func TestControlServiceQueuesApplyWithChoice(t *testing.T) {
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
	for _, c := range []struct {
		action  string
		running bool
	}{{"stop", false}, {"start", true}} {
		pub.Reset()
		if _, err := svc.ControlService(context.Background(), "org-1", created.Task.ID, c.action); err != nil {
			t.Fatal(err)
		}
		applies := applies(pub)
		if len(applies) != 1 || applies[0].Running != c.running {
			t.Fatalf("%s: applies %+v, want one with Running=%v", c.action, applies, c.running)
		}
	}
}

// A service restarted while its daemon was away is restarted when it is back;
// one stopped since is not.
func TestReapplyServicesRestartsMissed(t *testing.T) {
	svc, repo, pub, _ := newServiceWithCapture()
	seedRunner(t, repo, "org-1", "runner-a")
	ctx, insts := context.Background(), 1
	created, err := createOne(svc, ctx, "org-1", CreateTaskInput{
		RunnerIDs: []string{"runner-a"}, Name: "svc", Kind: domain.KindService, Instances: &insts, Script: serviceScript(),
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		action string
		want   int
	}{{"restart", 1}, {"stop", 0}} {
		if _, err := svc.ControlService(ctx, "org-1", created.Task.ID, tc.action); err != nil {
			t.Fatal(err)
		}
		pub.Reset()
		if err := svc.ReapplyServices(ctx, "org-1", "runner-a", "c-new"); err != nil {
			t.Fatal(err)
		}
		restarts := 0
		for _, c := range controls(pub) {
			if c.Action == "restart" {
				restarts++
			}
		}
		if restarts != tc.want {
			t.Errorf("after %s: %d restarts sent, want %d", tc.action, restarts, tc.want)
		}
	}
}
