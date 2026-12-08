package schedulerapp

import (
	"context"
	"log/slog"
	"strings"
	"testing"

	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/msg"
	"github.com/runwisp/station-backend/internal/services/scheduler/worker"
)

func raiseAlert(t *testing.T, tasks map[string]domain.Task, ev msg.ServiceAlertEvent) []msg.NotificationRaisedEvent {
	t.Helper()
	var got []msg.NotificationRaisedEvent
	repos := &enqFactory{bundle: worker.OrgRepos{Tasks: &enqTasks{tasks: tasks}}}
	raiseServiceAlert(context.Background(), repos,
		func(_ context.Context, e msg.NotificationRaisedEvent) { got = append(got, e) },
		slog.Default(), ev)
	return got
}

func TestRaiseServiceFatal_ResolvesStationTaskName(t *testing.T) {
	exit := 3
	got := raiseAlert(t, map[string]domain.Task{"01HXYZ": {ID: "01HXYZ", RunnerID: "box-1", Name: "web-api", Kind: domain.KindService}},
		msg.ServiceAlertEvent{OrgID: "org1", RunnerID: "box-1", Service: domain.ServiceRef{TaskID: "01HXYZ"}, LastExitCode: &exit, At: 1700000000000})
	if len(got) != 1 {
		t.Fatalf("raised = %+v", got)
	}
	e := got[0]
	if e.Kind != string(domain.KindServiceFatal) || e.TaskName != "web-api" || e.TaskID != "01HXYZ" || e.RunnerID != "box-1" {
		t.Errorf("event = %+v", e)
	}
	if e.Detail != "The runner gave up restarting it. Last exit code: 3." {
		t.Errorf("detail = %q", e.Detail)
	}
}

// A TOML-synced service is reported by its name: it resolves to the task of
// that name on the alert's runner, not a same-named one on another runner.
func TestRaiseServiceFatal_ResolvesSyncedServiceOnItsRunner(t *testing.T) {
	sync := "s1"
	tasks := map[string]domain.Task{
		"01OTHER": {ID: "01OTHER", RunnerID: "box-2", Name: "web", Kind: domain.KindService, Sync: &sync},
		"01MINE":  {ID: "01MINE", RunnerID: "box-1", Name: "web", Kind: domain.KindService, Sync: &sync},
	}
	got := raiseAlert(t, tasks, msg.ServiceAlertEvent{OrgID: "org1", RunnerID: "box-1", Service: domain.ServiceRef{TaskName: "web"}})
	if len(got) != 1 || got[0].TaskID != "01MINE" || got[0].TaskName != "web" {
		t.Fatalf("raised = %+v", got)
	}
}

// A daemon naming another runner's task by id doesn't alert as that task.
func TestRaiseServiceFatal_OtherRunnersTaskNotResolved(t *testing.T) {
	tasks := map[string]domain.Task{"01OTHER": {ID: "01OTHER", RunnerID: "box-2", Name: "billing", Kind: domain.KindService}}
	got := raiseAlert(t, tasks, msg.ServiceAlertEvent{OrgID: "org1", RunnerID: "box-1", Service: domain.ServiceRef{TaskID: "01OTHER"}})
	if len(got) != 1 || got[0].TaskID != "" || got[0].TaskName != "01OTHER" {
		t.Fatalf("raised = %+v", got)
	}
}

// A service with no task row under its key: the bare name is the display name
// and no task id is attached.
func TestRaiseServiceFatal_BareNameFallback(t *testing.T) {
	got := raiseAlert(t, nil, msg.ServiceAlertEvent{OrgID: "org1", RunnerID: "box-1", Service: domain.ServiceRef{TaskName: "my-local-svc"}})
	if len(got) != 1 || got[0].TaskName != "my-local-svc" || got[0].TaskID != "" {
		t.Fatalf("raised = %+v", got)
	}
}

func TestRaiseServiceFatal_IgnoresIncomplete(t *testing.T) {
	if got := raiseAlert(t, nil, msg.ServiceAlertEvent{OrgID: "org1"}); len(got) != 0 {
		t.Fatalf("raised = %+v", got)
	}
}

// A service running again after an alert is its all-clear, with no detail.
func TestRaiseServiceRecovered(t *testing.T) {
	got := raiseAlert(t, nil, msg.ServiceAlertEvent{OrgID: "org1", RunnerID: "box-1", Service: domain.ServiceRef{TaskName: "web"},
		State: string(domain.ServiceStateRunning)})
	if len(got) != 1 || got[0].Kind != string(domain.KindServiceRecovered) || got[0].Detail != "" {
		t.Fatalf("raised = %+v", got)
	}
}

// Exit code 0 says nothing about a degraded service, so it is left out.
func TestRaiseServiceDegraded_DropsExitCodeZero(t *testing.T) {
	zero := 0
	got := raiseAlert(t, nil, msg.ServiceAlertEvent{OrgID: "org1", RunnerID: "box-1", Service: domain.ServiceRef{TaskName: "web"},
		State: string(domain.ServiceStateDegraded), LastExitCode: &zero})
	if len(got) != 1 || strings.Contains(got[0].Detail, "exit code") {
		t.Fatalf("raised = %+v", got)
	}
}
