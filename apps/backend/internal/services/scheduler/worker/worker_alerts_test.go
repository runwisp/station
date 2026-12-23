package worker

import (
	"context"
	"testing"
	"time"

	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/msg"
	"github.com/runwisp/station-backend/internal/platform/memstate"
	"github.com/runwisp/station-backend/internal/platform/timex"
	"github.com/runwisp/station-backend/internal/services/scheduler/notifydelivery"
	"github.com/runwisp/station-backend/internal/services/scheduler/terminalize"
	"github.com/runwisp/station-backend/internal/testutil/pubrec"
)

func alertsTo(n *pubrec.Publisher) func(*Deps) {
	return func(d *Deps) {
		d.Terminalizer = terminalize.New(terminalize.Deps{Concurrency: d.Concurrency, Notifier: n, Clock: d.Clock})
	}
}

func TestProcessOrg_RunAlerts(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	started := now.Add(-90 * time.Minute)
	pending, running := domain.ExecutionStatusPending, domain.ExecutionStatusRunning
	execs := &memExecs{alertsDue: []domain.Execution{
		{ID: "long", TaskID: "a", RunnerID: "on", Status: running, StartedAt: &started},
		{ID: "queued", TaskID: "a", RunnerID: "on", Status: pending},
		{ID: "queued2", TaskID: "a", RunnerID: "on", Status: pending},
		{ID: "sent", TaskID: "a", RunnerID: "on", Status: domain.ExecutionStatusDispatched},
		{ID: "waiting", TaskID: "b", RunnerID: "off", Status: pending},
		{ID: "disabled", TaskID: "c", RunnerID: "on", Status: pending, TriggeredBy: domain.TriggerCodeSchedule},
		{ID: "gone", TaskID: "deleted", RunnerID: "on", Status: running},
	}}
	bundle := testBundle(&memSchedules{}, execs,
		domain.Task{ID: "a", Name: "backup", RunnerID: "on", Enabled: true},
		domain.Task{ID: "b", Name: "sync", RunnerID: "off", Enabled: true},
		domain.Task{ID: "c", RunnerID: "on"})
	n := &pubrec.Publisher{}
	w := newTestWorker(timex.NewFakeAt(now), bundle, live(domain.RunnerConnection{ID: "c1", RunnerID: "on"}), alertsTo(n))
	for range 2 { // claimed once: the second cycle raises nothing
		if _, err := w.processOrg(context.Background(), "org1"); err != nil {
			t.Fatal(err)
		}
	}
	type alert struct{ kind, reason, detail string }
	want := map[string]alert{
		"long":    {"run.long_running", "", "The run is still going after 1h30m."},
		"queued":  {"run.late", notifydelivery.LateQueued, "2 runs on this runner were due more than 15m ago. Waiting behind other runs."},
		"queued2": {"run.late", notifydelivery.LateQueued, "2 runs on this runner were due more than 15m ago. Waiting behind other runs."},
		"sent":    {"run.late", notifydelivery.LateSentToRunner, "It was due more than 15m ago. Sent to the runner, which hasn't reported a start."},
		"waiting": {"run.late", notifydelivery.LateRunnerOffline, "It was due more than 15m ago. The runner is offline."},
	}
	raised := pubrec.Payloads[msg.NotificationRaisedEvent](n)
	if len(raised) != len(want) {
		t.Errorf("raised %d alerts, want %d: %+v", len(raised), len(want), raised)
	}
	for _, ev := range raised {
		if got := (alert{ev.Kind, ev.EndReason, ev.Detail}); got != want[ev.ExecutionID] {
			t.Errorf("%s: %+v, want %+v", ev.ExecutionID, got, want[ev.ExecutionID])
		}
	}
}

// After a restart runners get the disconnect grace to reconnect before what
// waits for them counts as late, and the org wakes for it then.
func TestProcessOrg_RunAlertsWaitOutTheGrace(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	clk := timex.NewFakeAt(now)
	past, later := now.Add(-time.Hour), now.Add(10*time.Minute)
	execs := &memExecs{alertAt: &past, alertsDue: []domain.Execution{{ID: "x", TaskID: "a", RunnerID: "r1", Status: domain.ExecutionStatusPending}}}
	n := &pubrec.Publisher{}
	w := newTestWorker(clk, testBundle(&memSchedules{}, execs, domain.Task{ID: "a", RunnerID: "r1", Enabled: true}), alertsTo(n),
		func(d *Deps) { d.DisconnectGrace, d.FirstCycles = 30*time.Second, memstate.NewFirstCycles() })
	wake, err := w.processOrg(context.Background(), "org1")
	if err != nil || !wake.Equal(now.Add(30*time.Second)) {
		t.Fatalf("wake = %v, %v; want the end of the grace", wake, err)
	}
	if got := len(n.Events()); got != 0 {
		t.Fatalf("raised %d alerts inside the grace", got)
	}
	clk.Advance(30 * time.Second)
	execs.alertAt = &later
	if wake, err = w.processOrg(context.Background(), "org1"); err != nil || !wake.Equal(later) {
		t.Fatalf("wake = %v, %v; want the next alert %v", wake, err, later)
	}
	if got := len(n.Events()); got != 1 {
		t.Fatalf("raised %d alerts after the grace, want 1", got)
	}
}

func TestShortDuration(t *testing.T) {
	for d, want := range map[time.Duration]string{
		5 * time.Second: "5s", time.Minute: "1m", 10*time.Minute + 900*time.Millisecond: "10m",
		time.Hour: "1h", 90 * time.Minute: "1h30m", 26*time.Hour + 5*time.Second: "26h", 2*time.Hour + 10*time.Minute: "2h10m",
	} {
		if got := shortDuration(d); got != want {
			t.Errorf("shortDuration(%v) = %q, want %q", d, got, want)
		}
	}
}
