package statewriter

import (
	"context"
	"testing"
	"time"

	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/msg"
	"github.com/runwisp/station-backend/internal/platform/memstate"
	"github.com/runwisp/station-backend/internal/testutil/pubrec"
)

// CorrectLostExecution mimics the SQL guard: only a crashed/connection-lost
// row takes the runner's report.
func (r *testExecRepo) CorrectLostExecution(_ context.Context, id string, status domain.ExecutionStatus, _ *time.Time, exitCode *int, endReason *domain.EndReason, logPath *string, _ *int64, _ domain.TerminalReport, _ time.Time) (int64, error) {
	if r.parent.ID != id || !guessedEnd(r.parent, "") {
		return 0, nil
	}
	r.parent.Status = status
	r.parent.EndReason = endReason
	r.parent.ExitCode = exitCode
	if logPath != nil {
		r.parent.LogPath = logPath
	}
	return 1, nil
}

// A runner back after its grace reports success for a run the disconnect
// consumer crashed: the row takes the report and its archive, which is
// indexed, the timeline says so once, and the crash's pending retry is
// cancelled.
func TestHandle_TerminalCorrectsConnectionLost(t *testing.T) {
	exec := crashedParentWithRetry()
	w := newWriter(&customFactory{exec: exec, task: &multiTaskRepo{}, trigger: &testTriggerRepo{}}, memstate.NewConcurrencyChecker(nil), memstate.NewWakeIndex())
	var landed []string
	w.onArchive = func(orgID, executionID string) { landed = append(landed, orgID+"/"+executionID) }
	zero := 0
	ok := msg.ExecutionUpdateEvent{OrgID: "org1", ExecutionID: "p1", RunnerID: "r1", Status: string(domain.ExecutionStatusOK), ExitCode: &zero,
		LogPath: "org1/2026-01/p1.log.gz"}
	for range 2 { // the best-effort update and the queued report
		if err := w.handle(context.Background(), ok); err != nil {
			t.Fatalf("Handle: %v", err)
		}
	}
	if exec.parent.Status != domain.ExecutionStatusOK || exec.parent.ExitCode == nil || *exec.parent.ExitCode != 0 {
		t.Fatalf("parent = %s exit %v, want ok exit 0", exec.parent.Status, exec.parent.ExitCode)
	}
	corrected := 0
	for _, ev := range exec.events {
		if ev.Kind == domain.ExecutionEventCorrected {
			corrected++
		}
	}
	if corrected != 1 {
		t.Errorf("corrected timeline entries = %d, want 1: %+v", corrected, exec.events)
	}
	if len(exec.skipped) != 1 || exec.skipped[0].id != "p1-retry" || exec.skipped[0].reason != domain.EndReasonSuperseded {
		t.Errorf("skipped = %+v, want the retry superseded", exec.skipped)
	}
	if exec.terminalCalls != 0 || len(exec.inserted) != 0 {
		t.Errorf("correction ran the terminal path: calls=%d inserted=%d", exec.terminalCalls, len(exec.inserted))
	}
	if len(landed) != 1 || landed[0] != "org1/p1" {
		t.Errorf("archive landed calls = %v, want org1/p1 once", landed)
	}
}

// The disconnect crash wins the race against the runner's own terminal
// report (it lands between the report's read and its UPDATE): the report
// still corrects the crash, since the runner won't resend it once acked.
func TestHandle_TerminalCorrectsCrashThatWonTheRace(t *testing.T) {
	exec := crashedParentWithRetry()
	crashed := exec.parent
	exec.parent.Status, exec.parent.EndReason = domain.ExecutionStatusRunning, nil
	exec.beforeTerminal = func() { exec.parent = crashed }
	w := newWriter(&customFactory{exec: exec, task: &multiTaskRepo{}, trigger: &testTriggerRepo{}}, memstate.NewConcurrencyChecker(nil), memstate.NewWakeIndex())
	zero := 0
	if err := w.handle(context.Background(), msg.ExecutionUpdateEvent{OrgID: "org1", ExecutionID: "p1", RunnerID: "r1", Status: string(domain.ExecutionStatusOK), ExitCode: &zero}); err != nil {
		t.Fatalf("Handle: %v", err)
	}
	if exec.parent.Status != domain.ExecutionStatusOK {
		t.Fatalf("parent = %s, want the report's ok", exec.parent.Status)
	}
	if len(exec.skipped) != 1 || exec.skipped[0].id != "p1-retry" {
		t.Errorf("skipped = %+v, want the crash's retry superseded", exec.skipped)
	}
}

// Only the run's own runner revises the guess, and a fatal diagnostic never
// does: an not_found from a restarted daemon says nothing about how
// the run ended.
func TestHandle_ConnectionLostKeptWithoutOwnReport(t *testing.T) {
	cases := map[string]func(*Writer) error{
		"other runner": func(w *Writer) error {
			return w.handle(context.Background(), msg.ExecutionUpdateEvent{OrgID: "org1", ExecutionID: "p1", RunnerID: "r2", Status: string(domain.ExecutionStatusOK)})
		},
		"fatal diagnostic": func(w *Writer) error {
			return w.handleDiagnostic(context.Background(), msg.ExecutionDiagnosticEvent{OrgID: "org1", ExecutionID: "p1", RunnerID: "r1", Code: "not_found", Fatal: true})
		},
	}
	for name, send := range cases {
		t.Run(name, func(t *testing.T) {
			exec := crashedParentWithRetry()
			w := newWriter(&customFactory{exec: exec, task: &multiTaskRepo{}, trigger: &testTriggerRepo{}}, memstate.NewConcurrencyChecker(nil), memstate.NewWakeIndex())
			if err := send(w); err != nil {
				t.Fatal(err)
			}
			if exec.parent.Status != domain.ExecutionStatusCrashed || len(exec.skipped) != 0 {
				t.Errorf("status=%s skipped=%v, want crashed and the retry kept", exec.parent.Status, exec.skipped)
			}
		})
	}
}

// A stop resent after a long disconnect: the runner's stopped report
// replaces the stopped/abandoned guess and the timeline says so.
func TestHandle_TerminalCorrectsAbandonedStop(t *testing.T) {
	reason := domain.EndReasonAbandoned
	exec := &testExecRepo{parent: domain.Execution{ID: "p1", TaskID: "task1", RunnerID: "r1", Status: domain.ExecutionStatusStopped, EndReason: &reason}}
	w := newWriter(&customFactory{exec: exec, task: &multiTaskRepo{}, trigger: &testTriggerRepo{}}, memstate.NewConcurrencyChecker(nil), memstate.NewWakeIndex())
	code := 143
	if err := w.handle(context.Background(), msg.ExecutionUpdateEvent{OrgID: "org1", ExecutionID: "p1", RunnerID: "r1", Status: string(domain.ExecutionStatusStopped), ExitCode: &code}); err != nil {
		t.Fatal(err)
	}
	if exec.parent.EndReason != nil || exec.parent.ExitCode == nil || *exec.parent.ExitCode != 143 {
		t.Fatalf("parent end reason %v exit %v, want the runner's report", exec.parent.EndReason, exec.parent.ExitCode)
	}
	if len(exec.events) != 1 || exec.events[0].Kind != domain.ExecutionEventCorrected {
		t.Errorf("events = %+v, want one corrected entry", exec.events)
	}
}

// StopLostExecution mimics the SQL guard: only a crashed/connection-lost row.
func (r *testExecRepo) StopLostExecution(_ context.Context, id string, _ time.Time) (int64, error) {
	if r.parent.ID != id || !lostToDisconnect(r.parent, "") {
		return 0, nil
	}
	abandoned := domain.EndReasonAbandoned
	r.parent.Status, r.parent.EndReason = domain.ExecutionStatusStopped, &abandoned
	return 1, nil
}

// A user stops a run the disconnect consumer crashed, whose runner may still
// be running it: the row takes the stopped/abandoned guess, the crash's retry
// is skipped and the stop goes to the runner over the row's connection.
func TestHandle_StoppingConnectionLostSendsStop(t *testing.T) {
	exec := crashedParentWithRetry()
	conn := "c1"
	exec.parent.RunnerConnectionID = &conn
	stops := &pubrec.Publisher{}
	w := newStopWriter(exec, &multiTaskRepo{}, &testTriggerRepo{}, stops, &pubrec.Publisher{}, &pubrec.Publisher{})
	stop := msg.ExecutionUpdateEvent{OrgID: "org1", ExecutionID: "p1", Status: string(domain.ExecutionStatusStopping)}
	if err := w.handle(context.Background(), stop); err != nil {
		t.Fatal(err)
	}
	if exec.parent.Status != domain.ExecutionStatusStopped || exec.parent.EndReason == nil || *exec.parent.EndReason != domain.EndReasonAbandoned {
		t.Fatalf("parent = %s/%v, want stopped/abandoned", exec.parent.Status, exec.parent.EndReason)
	}
	if len(stops.Events()) != 1 {
		t.Fatalf("stop cmds = %d, want 1", len(stops.Events()))
	}
	if cmd := stops.Events()[0].Payload.(msg.ExecutionStopCmd); cmd.ExecutionID != "p1" || cmd.ConnectionID != "c1" || cmd.RunnerID != "r1" {
		t.Errorf("stop cmd = %+v", cmd)
	}
	superseded := false
	for _, s := range exec.skipped {
		superseded = superseded || (s.id == "p1-retry" && s.reason == domain.EndReasonSuperseded)
	}
	if !superseded {
		t.Errorf("skipped = %+v, want the retry superseded", exec.skipped)
	}

	// A second stop finds a stopped row: nothing more is sent.
	if err := w.handle(context.Background(), stop); err != nil {
		t.Fatal(err)
	}
	if len(stops.Events()) != 1 {
		t.Errorf("stop cmds after a repeat = %d, want 1", len(stops.Events()))
	}
}

// Both copies of the stop intent (queued report, best-effort event) can load
// the crashed row before either moves it: only one sends the stop.
func TestStopLost_RacingCopiesSendOnce(t *testing.T) {
	exec := crashedParentWithRetry()
	snapshot := exec.parent
	stops := &pubrec.Publisher{}
	w := newStopWriter(exec, &multiTaskRepo{}, &testTriggerRepo{}, stops, &pubrec.Publisher{}, &pubrec.Publisher{})
	for range 2 {
		if err := w.stopLost(context.Background(), exec, "org1", snapshot, time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	if len(stops.Events()) != 1 {
		t.Errorf("stop cmds = %d, want 1", len(stops.Events()))
	}
}
