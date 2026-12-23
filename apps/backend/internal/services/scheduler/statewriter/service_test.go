package statewriter

import (
	"context"
	"testing"

	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/msg"
	"github.com/runwisp/station-backend/internal/platform/memstate"
	"github.com/runwisp/station-backend/internal/platform/wire"
	"github.com/runwisp/station-backend/internal/testutil/pubrec"
)

// A service instance's run is recorded from its daemon's first update, then
// runs and ends like any run, without a station retry: its daemon restarts it.
func TestHandle_ServiceRunRecordedAndFinished(t *testing.T) {
	maxRetries, instances := 3, 2
	exec := &testExecRepo{}
	tasks := &multiTaskRepo{tasks: map[string]domain.Task{
		"svc1": {ID: "svc1", Name: "web", RunnerID: "r1", Kind: domain.KindService, Sync: new("s1"),
			RestartPolicy: domain.RestartAlways, MaxRetries: &maxRetries, Instances: &instances},
	}}
	w := newWriter(&customFactory{exec: exec, task: tasks, trigger: &testTriggerRepo{}}, memstate.NewConcurrencyChecker(nil), memstate.NewWakeIndex())
	svc := &msg.ServiceRun{Service: domain.ServiceRef{TaskName: "web"}, Instance: 1, ConnectionID: "c1", Fingerprint: "fp"}

	for _, status := range []domain.ExecutionStatus{domain.ExecutionStatusRunning, domain.ExecutionStatusErr} {
		if err := w.handle(context.Background(), msg.ExecutionUpdateEvent{
			OrgID: "org1", ExecutionID: "run1", RunnerID: "r1", Status: string(status), Service: svc,
		}); err != nil {
			t.Fatalf("handle %s: %v", status, err)
		}
	}
	p := exec.parent
	if p.TaskID != "svc1" || p.RunnerID != "r1" || *p.ServiceInstance != 1 ||
		*p.RunnerConnectionID != "c1" || *p.RunnerConnectionFingerprint != "fp" {
		t.Fatalf("recorded row = %+v", p)
	}
	if len(exec.running) != 1 || len(exec.terminal) != 1 {
		t.Fatalf("running %v, terminal %v", exec.running, exec.terminal)
	}
	if len(exec.inserted) != 0 {
		t.Fatalf("a service run must not be retried: %+v", exec.inserted)
	}

	// Its archive lands with the second terminal frame, and the log indexer
	// hears of it as of any run's.
	var landed []string
	w.onArchive = func(orgID, executionID string) { landed = append(landed, orgID+"/"+executionID) }
	if err := w.handle(context.Background(), msg.ExecutionUpdateEvent{
		OrgID: "org1", ExecutionID: "run1", RunnerID: "r1", Status: string(domain.ExecutionStatusErr), Service: svc,
		LogPath: "org1/2026-01/run1.log.gz", LogSize: 10,
	}); err != nil {
		t.Fatalf("handle archive: %v", err)
	}
	if len(exec.attached) != 1 || len(landed) != 1 || landed[0] != "org1/run1" {
		t.Fatalf("attached %v, landed %v; want the archive attached and indexed once", exec.attached, landed)
	}
}

// A run of a service the station doesn't know (or of another runner's, or
// named the way its daemon doesn't know it) is not recorded.
func TestHandle_ServiceRunOfUnknownService(t *testing.T) {
	exec := &testExecRepo{}
	tasks := &multiTaskRepo{tasks: map[string]domain.Task{
		"svc1": {ID: "svc1", Name: "web", RunnerID: "r2", Kind: domain.KindService, Sync: new("s1")},
		"svc2": {ID: "svc2", Name: "api", RunnerID: "r1", Kind: domain.KindService, Sync: new("s1")},
		"svc3": {ID: "svc3", Name: "db", RunnerID: "r1", Kind: domain.KindService},
	}}
	w := newWriter(&customFactory{exec: exec, task: tasks, trigger: &testTriggerRepo{}}, memstate.NewConcurrencyChecker(nil), memstate.NewWakeIndex())
	for _, ref := range []domain.ServiceRef{
		{TaskName: "web"}, {TaskID: "svc1"}, {TaskName: "nope"}, // another runner's, or none
		{TaskID: "svc2"}, {TaskName: "db"}, // named the way its daemon doesn't know it
		{TaskID: "svc3", TaskName: "db"}, // both
	} {
		if err := w.handle(context.Background(), msg.ExecutionUpdateEvent{
			OrgID: "org1", ExecutionID: "run1", RunnerID: "r1", Status: string(domain.ExecutionStatusRunning),
			Service: &msg.ServiceRun{Service: ref, ConnectionID: "c1"},
		}); err != nil {
			t.Fatalf("handle: %v", err)
		}
	}
	if exec.parent.ID != "" {
		t.Fatalf("recorded %+v", exec.parent)
	}
}

// A service run whose daemon-chosen ID is unsafe as an object-key segment is
// never recorded, even for the runner's own service.
func TestHandle_ServiceRunWithUnsafeIDNotRecorded(t *testing.T) {
	exec := &testExecRepo{}
	tasks := &multiTaskRepo{tasks: map[string]domain.Task{
		"svc1": {ID: "svc1", Name: "web", RunnerID: "r1", Kind: domain.KindService, Sync: new("s1")},
	}}
	w := newWriter(&customFactory{exec: exec, task: tasks, trigger: &testTriggerRepo{}}, memstate.NewConcurrencyChecker(nil), memstate.NewWakeIndex())
	if err := w.handle(context.Background(), msg.ExecutionUpdateEvent{
		OrgID: "org1", ExecutionID: "../../org2/2026-05", RunnerID: "r1", Status: string(domain.ExecutionStatusRunning),
		Service: &msg.ServiceRun{Service: domain.ServiceRef{TaskName: "web"}, ConnectionID: "c1"},
	}); err != nil {
		t.Fatalf("handle: %v", err)
	}
	if exec.parent.ID != "" {
		t.Fatalf("recorded %+v", exec.parent)
	}
}

// A service run that failed to start raises no run notification: its
// daemon's service.fatal covers it. Any other failed service run does.
func TestHandle_ServiceRunStartFailedIsQuiet(t *testing.T) {
	for _, c := range []struct {
		reason domain.EndReason
		want   int
	}{{domain.EndReasonStartFailed, 0}, {"", 1}} {
		exec := &testExecRepo{}
		tasks := &multiTaskRepo{tasks: map[string]domain.Task{
			"svc1": {ID: "svc1", Name: "web", RunnerID: "r1", Kind: domain.KindService, Sync: new("s1")},
		}}
		n := &pubrec.Publisher{}
		w := newWriterWithNotifier(&customFactory{exec: exec, task: tasks, trigger: &testTriggerRepo{}}, n)
		if err := w.handle(context.Background(), msg.ExecutionUpdateEvent{
			OrgID: "org1", ExecutionID: "run1", RunnerID: "r1", Status: string(domain.ExecutionStatusErr),
			EndReason: string(c.reason), Service: &msg.ServiceRun{Service: domain.ServiceRef{TaskName: "web"}, ConnectionID: "c1"},
		}); err != nil {
			t.Fatalf("handle: %v", err)
		}
		if raised := pubrec.Payloads[msg.NotificationRaisedEvent](n); len(raised) != c.want {
			t.Errorf("reason %q: raised %d, want %d: %+v", c.reason, len(raised), c.want, raised)
		}
	}
}

// A run numbered past the service's instances is not recorded: a daemon
// can't mint rows by counting up the instance number.
func TestHandle_ServiceRunPastInstancesNotRecorded(t *testing.T) {
	exec := &testExecRepo{}
	tasks := &multiTaskRepo{tasks: map[string]domain.Task{
		"svc1": {ID: "svc1", Name: "web", RunnerID: "r1", Kind: domain.KindService, Sync: new("s1")},
	}}
	w := newWriter(&customFactory{exec: exec, task: tasks, trigger: &testTriggerRepo{}}, memstate.NewConcurrencyChecker(nil), memstate.NewWakeIndex())
	if err := w.handle(context.Background(), msg.ExecutionUpdateEvent{
		OrgID: "org1", ExecutionID: "run1", RunnerID: "r1", Status: string(domain.ExecutionStatusRunning),
		Service: &msg.ServiceRun{Service: domain.ServiceRef{TaskName: "web"}, Instance: 1, ConnectionID: "c1"},
	}); err != nil {
		t.Fatalf("handle: %v", err)
	}
	if exec.parent.ID != "" {
		t.Fatalf("recorded %+v", exec.parent)
	}
}

// Only the queued copy of a service run's update applies: the best-effort
// event may overtake an earlier run of the same instance, which recording it
// first would then lose.
func TestHandleEvent_ServiceRunAppliedOnlyFromQueue(t *testing.T) {
	exec := &testExecRepo{}
	tasks := &multiTaskRepo{tasks: map[string]domain.Task{
		"svc1": {ID: "svc1", Name: "web", RunnerID: "r1", Kind: domain.KindService, Sync: new("s1")},
	}}
	w := newWriter(&customFactory{exec: exec, task: tasks, trigger: &testTriggerRepo{}}, memstate.NewConcurrencyChecker(nil), memstate.NewWakeIndex())
	ev := msg.ExecutionUpdateEvent{
		OrgID: "org1", ExecutionID: "run1", RunnerID: "r1", Status: string(domain.ExecutionStatusRunning),
		Service: &msg.ServiceRun{Service: domain.ServiceRef{TaskName: "web"}, ConnectionID: "c1"},
	}
	if err := w.handleEvent(context.Background(), ev); err != nil {
		t.Fatalf("handleEvent: %v", err)
	}
	if exec.parent.ID != "" || len(exec.running) != 0 {
		t.Fatalf("the best-effort event applied: recorded %+v, running %v", exec.parent, exec.running)
	}
	data, err := wire.Encode(ev)
	if err != nil {
		t.Fatal(err)
	}
	if err := w.HandleReport(context.Background(), data); err != nil {
		t.Fatalf("HandleReport: %v", err)
	}
	if exec.parent.ID != "run1" || len(exec.running) != 1 {
		t.Fatalf("the queued report recorded %+v, running %v; want run1 running", exec.parent, exec.running)
	}
}
