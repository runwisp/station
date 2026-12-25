package dispatch

import (
	"context"
	"encoding/json"
	"log/slog"
	"testing"
	"time"

	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/msg"
	"github.com/runwisp/station-backend/internal/platform/memstate"
	"github.com/runwisp/station-backend/internal/platform/timex"
	"github.com/runwisp/station-backend/internal/services/scheduler/offlinebackoff"
	"github.com/runwisp/station-backend/internal/services/scheduler/timeouts"
	"github.com/runwisp/station-backend/internal/testutil"
	"github.com/runwisp/station-backend/internal/testutil/pubrec"
)

func TestDecide_Reap(t *testing.T) {
	clk := timex.NewFakeAt(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC))
	reg := testutil.LiveRegistry()
	conc := memstate.NewConcurrencyChecker(nil)
	pub := &pubrec.Publisher{}
	repo := &fakeRepo{}
	d := newDispatcher(reg, conc, pub, clk)

	exec := domain.Execution{ID: "x1", DispatchAttempts: offlinebackoff.MaxAttempts}
	got, err := d.Decide(context.Background(), repo, fakeInserter{repo: repo}, "org1", exec, domain.Task{ID: "t1", Enabled: true}, domain.Runner{ID: "r1"}, PostEffectsRepos{Tasks: repo, Triggers: repo})
	if err != nil {
		t.Fatalf("Decide: %v", err)
	}
	if got != DecisionReap {
		t.Errorf("got %v want %v", got, DecisionReap)
	}
	if len(repo.terminal) != 1 || repo.terminal[0] != "x1" {
		t.Errorf("terminal: %v", repo.terminal)
	}
}

func TestDecide_OfflineRunner(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	clk := timex.NewFakeAt(now)
	reg := testutil.LiveRegistry() // empty registry
	conc := memstate.NewConcurrencyChecker(nil)
	pub := &pubrec.Publisher{}
	repo := &fakeRepo{}
	d := newDispatcher(reg, conc, pub, clk)

	exec := domain.Execution{ID: "x1", DispatchAttempts: 0}
	got, err := d.Decide(context.Background(), repo, fakeInserter{repo: repo}, "org1", exec, domain.Task{ID: "t1", Enabled: true}, domain.Runner{ID: "r1"}, PostEffectsRepos{})
	if err != nil {
		t.Fatalf("Decide: %v", err)
	}
	if got != DecisionDeferOffline {
		t.Errorf("got %v want %v", got, DecisionDeferOffline)
	}
	if repo.incremented != 1 {
		t.Errorf("incremented=%d want 1", repo.incremented)
	}
	wantNext := now.Add(1 * time.Minute)
	if !repo.lastDispatchAfter.Equal(wantNext) {
		t.Errorf("dispatchAfter=%v want %v", repo.lastDispatchAfter, wantNext)
	}
	// Per-attempt offline deferrals are no longer journalled: the live banner
	// reads dispatch_attempts + dispatch_after off the row. Writing one event
	// per pending per wake was the execution_events spam this fix removed.
	if len(repo.events) != 0 {
		t.Errorf("offline defer must write no timeline event, got %v", repo.events)
	}
}

func TestDecide_Happy_MarkDispatched(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	clk := timex.NewFakeAt(now)
	reg := testutil.LiveRegistry(
		domain.RunnerConnection{ID: "c1"},
	)
	conc := memstate.NewConcurrencyChecker(nil)
	pub := &pubrec.Publisher{}
	dp := &fakeDispatchPublisher{}
	repo := &fakeRepo{}
	d := newDispatcherWithQueue(reg, conc, pub, dp, clk)

	timeout := 5_000
	exec := domain.Execution{
		ID:          "x1",
		Priority:    7,
		TriggeredBy: domain.TriggerCodeSchedule,
		InputValues: map[string]string{"k": "v"},
	}
	task := domain.Task{ID: "t1", Enabled: true, Name: "build", Timeout: &timeout}
	got, err := d.Decide(context.Background(), repo, fakeInserter{repo: repo}, "org1", exec, task, domain.Runner{ID: "r1"}, PostEffectsRepos{})
	if err != nil {
		t.Fatalf("Decide: %v", err)
	}
	if got != DecisionDispatch {
		t.Errorf("got %v want %v", got, DecisionDispatch)
	}
	if len(repo.dispatched) != 1 || repo.dispatched[0] != "x1" {
		t.Errorf("dispatched: %v", repo.dispatched)
	}
	if repo.dispatchedDeadline == nil {
		t.Fatal("expected expected_terminal_by to be set")
	}
	// 5s timeout + 5s default gracefulStop + 30s grace.
	wantDeadline := now.Add(40 * time.Second)
	if !repo.dispatchedDeadline.Equal(wantDeadline) {
		t.Errorf("deadline=%v want %v", *repo.dispatchedDeadline, wantDeadline)
	}
	if len(dp.calls) != 1 {
		t.Fatalf("expected 1 dispatch publish, got %d", len(dp.calls))
	}
	got1 := dp.calls[0]
	if got1.cmd.OrgID != "org1" || got1.cmd.RunnerID != "r1" || got1.cmd.ConnectionID != "c1" {
		t.Errorf("cmd identity: %+v", got1.cmd)
	}
	if got1.cmd.TaskName != "build" || got1.cmd.Priority != 7 {
		t.Errorf("cmd metadata: %+v", got1.cmd)
	}
	if got1.cmd.TriggeredBy != string(domain.TriggerSchedule) {
		t.Errorf("triggeredBy=%q want %q", got1.cmd.TriggeredBy, domain.TriggerSchedule)
	}
	if got1.cmd.Timeout == nil || *got1.cmd.Timeout != 5000 {
		t.Errorf("timeout=%v", got1.cmd.Timeout)
	}
	if v, ok := got1.cmd.InputValues["k"]; !ok || v != "v" {
		t.Errorf("inputValues lost: %+v", got1.cmd.InputValues)
	}
}

func TestDecide_Reap_UsesAbandonedReason(t *testing.T) {
	clk := timex.NewFakeAt(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC))
	reg := testutil.LiveRegistry()
	conc := memstate.NewConcurrencyChecker(nil)
	pub := &pubrec.Publisher{}
	repo := &fakeRepo{}
	d := newDispatcher(reg, conc, pub, clk)

	exec := domain.Execution{ID: "x1", DispatchAttempts: offlinebackoff.MaxAttempts}
	if _, err := d.Decide(context.Background(), repo, fakeInserter{repo: repo}, "org1", exec, domain.Task{ID: "t1", Enabled: true}, domain.Runner{ID: "r1"}, PostEffectsRepos{Tasks: repo, Triggers: repo}); err != nil {
		t.Fatalf("Decide: %v", err)
	}
	if got := repo.terminalReason["x1"]; got != domain.EndReasonAbandoned {
		t.Errorf("end reason = %q, want %q", got, domain.EndReasonAbandoned)
	}
}

// The reap terminalizes crashed/abandoned and raises the notification event;
// the delivery consumer maps exactly that pair to run.missed.
func TestDecide_Reap_RaisesAbandonedTerminalEvent(t *testing.T) {
	clk := timex.NewFakeAt(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC))
	pub := &pubrec.Publisher{}
	repo := &fakeRepo{}
	d := newDispatcher(testutil.LiveRegistry(), memstate.NewConcurrencyChecker(nil), pub, clk)

	exec := domain.Execution{ID: "x1", DispatchAttempts: offlinebackoff.MaxAttempts}
	if _, err := d.Decide(context.Background(), repo, fakeInserter{repo: repo}, "org1", exec, domain.Task{ID: "t1", Enabled: true, Name: "nightly"}, domain.Runner{ID: "r1"}, PostEffectsRepos{Tasks: repo, Triggers: repo}); err != nil {
		t.Fatalf("Decide: %v", err)
	}
	if raised := pubrec.Payloads[msg.NotificationRaisedEvent](pub); len(raised) != 1 {
		t.Fatalf("raised = %+v, want 1", raised)
	}
	got := pubrec.Payloads[msg.NotificationRaisedEvent](pub)[0]
	if got.Status != string(domain.ExecutionStatusCrashed) || got.EndReason != string(domain.EndReasonAbandoned) || got.TaskName != "nightly" {
		t.Errorf("raised event = %+v", got)
	}
}

func TestDecide_Happy_ArmsAckDeadline(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	clk := timex.NewFakeAt(now)
	reg := testutil.LiveRegistry(domain.RunnerConnection{ID: "c1"})
	conc := memstate.NewConcurrencyChecker(nil)
	repo := &fakeRepo{}
	d := newDispatcher(reg, conc, &pubrec.Publisher{}, clk)

	if _, err := d.Decide(context.Background(), repo, fakeInserter{repo: repo}, "org1",
		domain.Execution{ID: "x1"}, domain.Task{ID: "t1", Enabled: true}, domain.Runner{ID: "r1"}, PostEffectsRepos{}); err != nil {
		t.Fatalf("Decide: %v", err)
	}
	if repo.ackDeadline == nil {
		t.Fatal("expected ack deadline to be armed")
	}
	if want := now.Add(timeouts.AckTimeout); !repo.ackDeadline.Equal(want) {
		t.Errorf("ackDeadline=%v want %v", *repo.ackDeadline, want)
	}
	// Timeline carries the dispatched event.
	var found bool
	for _, ev := range repo.events {
		if ev.Kind == domain.ExecutionEventDispatched {
			found = true
		}
	}
	if !found {
		t.Errorf("missing dispatched timeline event: %+v", repo.events)
	}
}

// A container run builds its image before the daemon starts its timeout, so
// its deadline leaves room for the build; a synced task says so in its
// resolved script.
func TestDecide_ContainerDeadlineAllowsBuild(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	timeout := 5_000
	for _, task := range []domain.Task{
		{ID: "t1", Enabled: true, Timeout: &timeout, Script: json.RawMessage(`{"type":"container"}`)},
		{ID: "t2", Enabled: true, Timeout: &timeout, Script: json.RawMessage(`{"type":"config"}`), ResolvedScript: json.RawMessage(`{"type":"container"}`)},
	} {
		repo := &fakeRepo{}
		d := newDispatcher(testutil.LiveRegistry(domain.RunnerConnection{ID: "c1"}), memstate.NewConcurrencyChecker(nil), &pubrec.Publisher{}, timex.NewFakeAt(now))
		if _, err := d.Decide(context.Background(), repo, fakeInserter{repo: repo}, "org1", domain.Execution{ID: "x1"}, task, domain.Runner{ID: "r1"}, PostEffectsRepos{}); err != nil {
			t.Fatalf("Decide: %v", err)
		}
		want := now.Add(40*time.Second + timeouts.ContainerBuildGrace)
		if repo.dispatchedDeadline == nil || !repo.dispatchedDeadline.Equal(want) {
			t.Errorf("%s: deadline=%v want %v", task.ID, repo.dispatchedDeadline, want)
		}
	}
}

// TestDecide_LogStorageModes pins the per-execution log storage resolution
// (task, else deployment default) and what each mode puts in the dispatch:
// only stream asks for chunks and points log_path at the chunk prefix;
// archive and runner leave both unset (the daemon asks for an archive
// target when the run ends).
func TestDecide_LogStorageModes(t *testing.T) {
	cases := []struct {
		name     string
		task     domain.LogStorage
		def      domain.LogStorage
		uploads  bool
		want     domain.LogStorage
		wantPath string
	}{
		{name: "task picks runner", task: domain.LogStorageRunner, def: domain.LogStorageStream, uploads: true, want: domain.LogStorageRunner},
		{name: "task picks archive", task: domain.LogStorageArchive, def: domain.LogStorageStream, uploads: true, want: domain.LogStorageArchive},
		{name: "default applies", def: domain.LogStorageStream, uploads: true, want: domain.LogStorageStream, wantPath: "org1/chunks/x1/"},
		{name: "no default means archive", uploads: true, want: domain.LogStorageArchive},
		{name: "no store keeps logs on the runner", task: domain.LogStorageStream, want: domain.LogStorageRunner},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			dp := &fakeDispatchPublisher{}
			repo := &fakeRepo{}
			d := New(Deps{
				Registry:          testutil.LiveRegistry(domain.RunnerConnection{ID: "c1"}),
				Concurrency:       memstate.NewConcurrencyChecker(nil),
				Publisher:         &pubrec.Publisher{},
				DispatchPublisher: dp,
				LogUploads:        c.uploads,
				DefaultLogStorage: c.def,
				Clock:             timex.NewFakeAt(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)),
				Logger:            slog.Default(),
			})
			task := domain.Task{ID: "t1", Enabled: true, LogStorage: c.task}
			if _, err := d.Decide(context.Background(), repo, fakeInserter{repo: repo}, "org1", domain.Execution{ID: "x1"}, task, domain.Runner{ID: "r1"}, PostEffectsRepos{}); err != nil {
				t.Fatalf("Decide: %v", err)
			}
			if len(dp.calls) != 1 {
				t.Fatalf("dispatch publishes = %d", len(dp.calls))
			}
			cmd := dp.calls[0].cmd
			if cmd.LogStorage != c.want {
				t.Errorf("cmd log storage=%q, want %q", cmd.LogStorage, c.want)
			}
			if cmd.Attempt != 1 {
				t.Errorf("cmd attempt=%d, want 1 (first try)", cmd.Attempt)
			}
			if got := repo.dispatchedLogPath["x1"]; got != c.wantPath {
				t.Errorf("log_path at dispatch = %q, want %q", got, c.wantPath)
			}
		})
	}
}

// A run starts with its task's script as it is now, not as it was when the
// run was queued.
func TestDecide_SendsCurrentScript(t *testing.T) {
	repo, dp := &fakeRepo{}, &fakeDispatchPublisher{}
	clk := timex.NewFakeAt(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC))
	d := newDispatcherWithQueue(testutil.LiveRegistry(domain.RunnerConnection{ID: "c1"}), memstate.NewConcurrencyChecker(nil), &pubrec.Publisher{}, dp, clk)
	old, now := json.RawMessage(`{"type":"shell","script":"old"}`), json.RawMessage(`{"type":"shell","script":"new"}`)
	if _, err := d.Decide(context.Background(), repo, fakeInserter{repo: repo}, "org1", domain.Execution{ID: "x1", TaskID: "t1", Script: old},
		domain.Task{ID: "t1", Enabled: true, Script: now}, domain.Runner{ID: "r1"}, PostEffectsRepos{Tasks: repo, Triggers: repo}); err != nil {
		t.Fatal(err)
	}
	if len(dp.calls) != 1 || string(dp.calls[0].cmd.Script) != string(now) || string(repo.dispatchedScript) != string(now) {
		t.Fatalf("sent %+v, stored %s, want the current script in both", dp.calls, repo.dispatchedScript)
	}
}
