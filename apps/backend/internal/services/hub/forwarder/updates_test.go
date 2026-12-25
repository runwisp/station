package forwarder

import (
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/runwisp/station-backend/internal/platform/ptr"

	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/logobject"
	"github.com/runwisp/station-backend/internal/msg"
	"github.com/runwisp/station-backend/internal/platform/timex"
	"github.com/runwisp/station-backend/internal/protocol/daemon"
	"github.com/runwisp/station-backend/internal/services/hub/wsserver"
	"github.com/runwisp/station-backend/internal/testutil/pubrec"
)

func finished(reason daemon.EndReason, isFailure *bool) daemon.ExecutionUpdate {
	return daemon.ExecutionUpdate{Seq: 7, ExecutionID: "exe-1", Status: daemon.ExecutionStatusFinished, Reason: reason, IsFailure: isFailure}
}

func onlyEvent(t *testing.T, pub *pubrec.Publisher) msg.ExecutionUpdateEvent {
	t.Helper()
	calls := pub.Events()
	if len(calls) == 0 {
		t.Fatal("nothing published")
	}
	ev, ok := calls[0].Payload.(msg.ExecutionUpdateEvent)
	if !ok {
		t.Fatalf("payload %T", calls[0].Payload)
	}
	return ev
}

func TestExecutionUpdate_ReasonMapping(t *testing.T) {
	cases := []struct {
		reason    daemon.EndReason
		isFailure *bool
		want      domain.ExecutionStatus
	}{
		{"succeeded", new(false), domain.ExecutionStatusOK},
		{"failed", new(true), domain.ExecutionStatusErr},
		// isFailure alone decides pass or fail: an output rule fails a clean
		// exit, the failures rules forgive a non-zero one.
		{"succeeded", new(true), domain.ExecutionStatusErr},
		{"failed", new(false), domain.ExecutionStatusOK},
		{"succeeded", nil, domain.ExecutionStatusOK},
		{"failed", nil, domain.ExecutionStatusErr},
		{"stopped", new(true), domain.ExecutionStatusStopped},
		{"timeout", new(true), domain.ExecutionStatusTimeout},
		{"skipped", new(false), domain.ExecutionStatusSkip},
		{"dst_skipped", new(false), domain.ExecutionStatusSkip},
		// Reasons with no status of their own, and ones this build has
		// never heard of, fall back to isFailure.
		{"crashed", new(true), domain.ExecutionStatusErr},
		{"log_overflow", new(false), domain.ExecutionStatusOK},
		{"brand_new_reason", new(false), domain.ExecutionStatusOK},
		{"brand_new_reason", new(true), domain.ExecutionStatusErr},
		{"brand_new_reason", nil, domain.ExecutionStatusErr},
	}
	for _, tc := range cases {
		pub := &pubrec.Publisher{}
		f := newForwarder(newSender(nil), pub)
		if err := f.OnInbound(frame(daemon.TypeExecutionUpdate, "c-1", finished(tc.reason, tc.isFailure))); !errors.Is(err, wsserver.ErrAwaitApply) {
			t.Fatalf("%s: %v", tc.reason, err)
		}
		if ev := onlyEvent(t, pub); ev.Status != string(tc.want) || ptr.Deref(ev.IsFailure) != ptr.Deref(tc.isFailure) {
			t.Errorf("%s/%v: status %q, want %q", tc.reason, ptr.Deref(tc.isFailure), ev.Status, tc.want)
		}
	}
}

// The daemon reasons that explain a run are kept as its end reason; plain
// outcomes and unknown reasons leave it empty (it is a bounded metric label).
func TestExecutionUpdate_EndReason(t *testing.T) {
	cases := map[daemon.EndReason]domain.EndReason{
		"start_failed":     domain.EndReasonStartFailed,
		"skipped":          domain.EndReasonConcurrencyLimit,
		"queue_full":       domain.EndReasonQueueLimit,
		"crashed":          domain.EndReasonCrashed,
		"log_overflow":     domain.EndReasonLogOverflow,
		"unhealthy":        domain.EndReasonUnhealthy,
		"out_of_memory":    domain.EndReasonOutOfMemory,
		"daemon_stopped":   domain.EndReasonDaemonStopped,
		"missed":           domain.EndReasonMissed,
		"dst_skipped":      domain.EndReasonDSTSkipped,
		"failed":           "",
		"stopped":          "",
		"brand_new_reason": "",
	}
	for reason, want := range cases {
		pub := &pubrec.Publisher{}
		f := newForwarder(newSender(nil), pub)
		_ = f.OnInbound(frame(daemon.TypeExecutionUpdate, "c-1", finished(reason, new(true))))
		if got := onlyEvent(t, pub).EndReason; got != string(want) {
			t.Errorf("%s: endReason %q, want %q", reason, got, want)
		}
	}
}

func TestExecutionUpdate_FinishedCarriesReport(t *testing.T) {
	pub := &pubrec.Publisher{}
	queue := &pubrec.Publisher{}
	f := New(Deps{Sender: newSender(nil), Publisher: pub, QueuePublisher: queue, Logger: slog.New(slog.DiscardHandler)})
	start, end := time.Unix(100, 0).UTC(), time.Unix(160, 0).UTC()
	up := finished("failed", new(true))
	up.StartedAt, up.FinishedAt, up.ExitCode = start.UnixMilli(), end.UnixMilli(), new(3)
	up.Usage = &daemon.ExecutionUsage{PeakMemoryBytes: new(int64(1024)), CpuTimeMs: new(int64(50))}
	key := logobject.LogObjectKey("org-1", "exe-1", start)
	up.Log = &daemon.LogArchive{Key: key, Bytes: 99, Chunks: new(2), FirstLine: 120_000}

	// Queued for the state writer: the daemon is acked once it's applied.
	if err := f.OnInbound(frame(daemon.TypeExecutionUpdate, "c-1", up)); !errors.Is(err, wsserver.ErrAwaitApply) {
		t.Fatalf("err = %v, want ErrAwaitApply", err)
	}
	ev := onlyEvent(t, pub)
	if ev.Status != "err" || *ev.ExitCode != 3 || !ev.StartedAt.Equal(start) || !ev.FinishedAt.Equal(end) ||
		*ev.PeakMemoryBytes != 1024 || *ev.CPUTimeMs != 50 || ev.LogPath != key ||
		ev.LogSize != 99 || *ev.LogChunks != 2 || ev.LogFirstLine != 120_000 || ev.RunnerID != "rnr-1" {
		t.Fatalf("event = %+v", ev)
	}
	calls := queue.Events()
	if len(calls) != 1 || calls[0].Topic != msg.TopicExecutionReport("org-1") {
		t.Fatalf("queued = %+v", calls)
	}
	if q, _ := calls[0].Payload.(msg.ExecutionUpdateEvent); q.ConnectionID != "c-1" || q.Seq != 7 {
		t.Fatalf("queued report names %q/%d, want c-1/7", q.ConnectionID, q.Seq)
	}
}

// An update without a seq is never sent by a real daemon, so it reaches
// neither path to the state writer every org shares.
func TestExecutionUpdate_UnsequencedDropped(t *testing.T) {
	pub, queue := &pubrec.Publisher{}, &pubrec.Publisher{}
	f := New(Deps{Sender: newSender(nil), Publisher: pub, QueuePublisher: queue, Logger: slog.New(slog.DiscardHandler)})
	up := finished("succeeded", new(false))
	up.Seq = 0
	if err := f.OnInbound(frame(daemon.TypeExecutionUpdate, "c-1", up)); err != nil {
		t.Fatalf("err = %v, want nil", err)
	}
	if n := len(pub.Events()) + len(queue.Events()); n != 0 {
		t.Fatalf("published %d times", n)
	}
}

// One org's flood of updates stops at its best-effort budget, so the state
// writer's shared mailbox still has room for other orgs; its sequenced
// updates still reach the queue.
func TestExecutionUpdate_BestEffortBudgetPerOrg(t *testing.T) {
	pub, queue := &pubrec.Publisher{}, &pubrec.Publisher{}
	clk := timex.NewFake()
	f := New(Deps{Sender: newSender(nil), Publisher: pub, QueuePublisher: queue, Logger: slog.New(slog.DiscardHandler), Clock: clk})
	running := daemon.ExecutionUpdate{Seq: 1, ExecutionID: "exe-1", Status: daemon.ExecutionStatusRunning}
	for range updatesPerSecond + 10 {
		_ = f.OnInbound(frame(daemon.TypeExecutionUpdate, "c-1", running))
	}
	if n := len(pub.Events()); n != updatesPerSecond {
		t.Fatalf("published %d best-effort, want %d", n, updatesPerSecond)
	}
	if n := len(queue.Events()); n != updatesPerSecond+10 {
		t.Fatalf("queued %d, want every update", n)
	}
	other := frame(daemon.TypeExecutionUpdate, "c-2", running)
	other.OrgID = "org-2"
	_ = f.OnInbound(other)
	clk.Advance(time.Second)
	_ = f.OnInbound(frame(daemon.TypeExecutionUpdate, "c-1", running))
	if n := len(pub.Events()); n != updatesPerSecond+2 {
		t.Fatalf("published %d, want another org's and the next second's too", n)
	}
}

// The log key is a trust boundary: one outside this execution's own key is
// dropped with its size and chunks, and the execution still finishes.
func TestExecutionUpdate_RejectsForeignLogKey(t *testing.T) {
	pub := &pubrec.Publisher{}
	f := newForwarder(newSender(nil), pub)
	up := finished("succeeded", new(false))
	up.Log = &daemon.LogArchive{Key: logobject.LogObjectKey("org-2", "exe-1", time.Now()), Bytes: 99, Chunks: new(2)}
	_ = f.OnInbound(frame(daemon.TypeExecutionUpdate, "c-1", up))
	if ev := onlyEvent(t, pub); ev.LogPath != "" || ev.LogSize != 0 || ev.LogChunks != nil || ev.Status != "ok" {
		t.Fatalf("event = %+v", ev)
	}
}

// A running update waits on the queue publish: its failure fails the
// hand-off, so the update is not acked and the daemon resends it.
func TestExecutionUpdate_HandOffFailure(t *testing.T) {
	queue := &pubrec.Publisher{Err: errors.New("queue down")}
	f := New(Deps{Sender: newSender(nil), Publisher: &pubrec.Publisher{}, QueuePublisher: queue, Logger: slog.New(slog.DiscardHandler)})
	err := f.OnInbound(frame(daemon.TypeExecutionUpdate, "c-1", daemon.ExecutionUpdate{
		Seq: 2, ExecutionID: "exe-1", Status: daemon.ExecutionStatusRunning,
	}))
	if err == nil {
		t.Fatal("a failed queue publish must fail the hand-off")
	}
}

// Updates that can never apply are handed off (acked) all the same.
func TestExecutionUpdate_UnapplicableAcked(t *testing.T) {
	pub := &pubrec.Publisher{}
	f := newForwarder(newSender(nil), pub)
	for _, data := range []any{
		"not an object",
		daemon.ExecutionUpdate{Seq: 3, Status: daemon.ExecutionStatusRunning},
		daemon.ExecutionUpdate{Seq: 4, ExecutionID: "exe-1", Status: "paused"},
		// Acceptance is the dispatch's result, never an update.
		daemon.ExecutionUpdate{Seq: 6, ExecutionID: "exe-1", Status: daemon.ExecutionStatusAccepted},
		// A daemon names its service runs: an ID that could climb out of
		// its org's blob folder never gets past the hub.
		daemon.ExecutionUpdate{Seq: 5, ExecutionID: "../../org-2/2026-05", TaskID: "web", Status: daemon.ExecutionStatusRunning},
	} {
		if err := f.OnInbound(frame(daemon.TypeExecutionUpdate, "c-1", data)); err != nil {
			t.Fatalf("%v: %v", data, err)
		}
	}
	if n := len(pub.Events()); n != 0 {
		t.Fatalf("published %d events for unusable updates", n)
	}
}

func TestHello_PublishesInventory(t *testing.T) {
	pub := &pubrec.Publisher{}
	f := newForwarder(newSender(nil), pub)
	_ = f.OnInbound(frame(daemon.TypeHello, "c-1", daemon.Hello{InstallID: "i", Executions: []daemon.InventoryEntry{
		{ExecutionID: "exe-1", Status: daemon.ExecutionStatusRunning},
		{ExecutionID: "exe-2", Status: daemon.ExecutionStatusFinished},
	}, Services: []string{"svc-1"}}))
	calls := pub.Events()
	ev, ok := calls[0].Payload.(msg.RunnerInventoryEvent)
	if len(calls) != 1 || !ok || calls[0].Topic != msg.TopicRunnerInventory("org-1", "rnr-1") ||
		ev.ConnectionID != "c-1" || len(ev.ExecutionIDs) != 2 || len(ev.Services) != 1 || ev.Services[0] != "svc-1" {
		t.Fatalf("published %+v", calls)
	}
	// An empty inventory is still published: it crashes what the daemon lost.
	pub = &pubrec.Publisher{}
	f = newForwarder(newSender(nil), pub)
	_ = f.OnInbound(frame(daemon.TypeHello, "c-1", daemon.Hello{InstallID: "i"}))
	if ev := pub.Events()[0].Payload.(msg.RunnerInventoryEvent); ev.ExecutionIDs == nil {
		t.Fatal("nil execution ids")
	}
}

func TestOnInbound_UnknownTypeUnhandled(t *testing.T) {
	f := newForwarder(newSender(nil), &pubrec.Publisher{})
	if err := f.OnInbound(frame("future:thing", "c-1", nil)); !errors.Is(err, wsserver.ErrUnhandled) {
		t.Fatalf("err = %v", err)
	}
}

// Every reason the spec lists maps to a status or an end reason, except the
// plain pass and fail that isFailure decides; one that maps to neither would
// silently fall back to isFailure.
func TestEveryEndReasonMapped(t *testing.T) {
	for _, r := range daemon.EndReasonValues {
		if r == daemon.EndReasonSucceeded || r == daemon.EndReasonFailed {
			continue
		}
		_, st := reasonStatus[r]
		_, er := reasonEndReason[r]
		if !st && !er {
			t.Errorf("end reason %q maps to nothing", r)
		}
	}
}

// A run killed by a signal has no exit code: the update's ExitCode stays nil,
// so nothing reports one (not -1, not 0).
func TestExecutionUpdate_SignalKilledHasNoExitCode(t *testing.T) {
	pub := &pubrec.Publisher{}
	queue := &pubrec.Publisher{}
	f := New(Deps{Sender: newSender(nil), Publisher: pub, QueuePublisher: queue, Logger: slog.New(slog.DiscardHandler)})
	up := finished("stopped", new(true))
	up.Signal = "SIGKILL"
	if err := f.OnInbound(frame(daemon.TypeExecutionUpdate, "c-1", up)); !errors.Is(err, wsserver.ErrAwaitApply) {
		t.Fatalf("err = %v, want ErrAwaitApply", err)
	}
	ev := onlyEvent(t, pub)
	if ev.ExitCode != nil {
		t.Fatalf("exit code = %d, want none for a signal", *ev.ExitCode)
	}
	if ev.Signal != "SIGKILL" {
		t.Fatalf("signal = %q, want SIGKILL", ev.Signal)
	}
}

// The best-effort copy names its connection too, so the state writer can
// tell a late running report from a connection it gave up on.
func TestExecutionUpdate_BestEffortCopyNamesConnection(t *testing.T) {
	pub := &pubrec.Publisher{}
	f := newForwarder(newSender(nil), pub)
	up := daemon.ExecutionUpdate{Seq: 3, ExecutionID: "exe-1", Status: daemon.ExecutionStatusRunning}
	_ = f.OnInbound(frame(daemon.TypeExecutionUpdate, "c-1", up))
	if ev := onlyEvent(t, pub); ev.ConnectionID != "c-1" {
		t.Fatalf("best-effort copy connection = %q, want c-1", ev.ConnectionID)
	}
}

// A signal outside the spec's pattern or length is dropped; the update still
// applies.
func TestExecutionUpdate_SignalValidated(t *testing.T) {
	for sig, want := range map[string]string{
		"SIGKILL": "SIGKILL", "SIGRTMIN+3": "SIGRTMIN+3", "kill": "", "SIG": "",
		"SIG\nKILL": "", "SIG" + strings.Repeat("A", 30): "",
	} {
		pub := &pubrec.Publisher{}
		f := newForwarder(newSender(nil), pub)
		up := finished("failed", new(true))
		up.Signal = sig
		if err := f.OnInbound(frame(daemon.TypeExecutionUpdate, "c-1", up)); !errors.Is(err, wsserver.ErrAwaitApply) {
			t.Fatalf("%q: %v", sig, err)
		}
		if got := onlyEvent(t, pub).Signal; got != want {
			t.Errorf("signal %q stored as %q, want %q", sig, got, want)
		}
	}
}

// Only a key of the kind upload:request issues for this execution's archive
// is recorded: its chunk prefix, or another execution's or org's archive,
// drops the update's log.
func TestExecutionUpdate_LogKeyMustBeTheArchive(t *testing.T) {
	at := time.Unix(100, 0).UTC()
	for key, want := range map[string]bool{
		logobject.LogObjectKey("org-1", "exe-1", at): true,
		logobject.ChunkPrefix("org-1", "exe-1"):      false,
		logobject.LogObjectKey("org-1", "exe-2", at): false,
		logobject.LogObjectKey("org-2", "exe-1", at): false,
	} {
		pub := &pubrec.Publisher{}
		f := newForwarder(newSender(nil), pub)
		up := finished("succeeded", new(false))
		up.Log = &daemon.LogArchive{Key: key, Bytes: 10}
		_ = f.OnInbound(frame(daemon.TypeExecutionUpdate, "c-1", up))
		if got := onlyEvent(t, pub).LogPath != ""; got != want {
			t.Errorf("key %q recorded = %v, want %v", key, got, want)
		}
	}
}
