package forwarder

import (
	"log/slog"
	"slices"
	"testing"
	"time"

	"github.com/runwisp/station-backend/internal/msg"
	"github.com/runwisp/station-backend/internal/platform/timex"
	"github.com/runwisp/station-backend/internal/protocol/daemon"
	"github.com/runwisp/station-backend/internal/services/hub/wsserver"
	"github.com/runwisp/station-backend/internal/testutil/pubrec"
)

func listen(viewer string) msg.LogListenCmd {
	return msg.LogListenCmd{OrgID: "org-1", RunnerID: "rnr-1", ExecutionID: "exe-A", ViewerID: viewer, FromLine: 40}
}

func stop(viewer string) msg.LogStopCmd {
	return msg.LogStopCmd{OrgID: "org-1", RunnerID: "rnr-1", ExecutionID: "exe-A", ViewerID: viewer}
}

func viewerForwarder(sender *fakeSender) (*Forwarder, *timex.FakeClock, *pubrec.Publisher) {
	clk := timex.NewFake()
	pub := &pubrec.Publisher{}
	return New(Deps{QueuePublisher: &pubrec.Publisher{}, Sender: sender, Publisher: pub, Logger: slog.New(slog.DiscardHandler), Clock: clk}), clk, pub
}

// The first viewer opens one following subscription from its position; a
// second viewer shares it, and only the last one leaving ends it.
func TestViewers_SubscribeLifecycle(t *testing.T) {
	sender := newSender(map[string][]string{"org-1:rnr-1": {"c-1"}})
	f, _, pub := viewerForwarder(sender)

	f.onListen(listen("v1"))
	f.onListen(listen("v2"))
	subs := sender.sent(daemon.TypeLogSubscribe)
	if len(subs) != 1 {
		t.Fatalf("subscribes = %d, want 1", len(subs))
	}
	data := subs[0].cmd.Data.(daemon.LogSubscribe)
	if !data.Follow || data.FromLine != 40 || data.ExecutionID != "exe-A" || subs[0].cmd.Timeout >= 0 {
		t.Fatalf("subscribe = %+v", subs[0].cmd)
	}

	// Its lines become one log event per frame.
	subs[0].cmd.OnFrame(daemon.TypeLogLines, mustRaw(daemon.LogLines{
		Lines: []daemon.LogLine{{N: 40, Stream: daemon.LogStreamStderr, Text: "a"}, {N: 41, Stream: "future", Text: "b"}},
		Gap:   &daemon.LogGap{From: 10, To: 20},
	}))
	calls := pub.Events()
	ev, ok := calls[0].Payload.(msg.ExecutionLogEvent)
	if len(calls) != 1 || !ok || calls[0].Topic != msg.TopicExecutionLog || len(ev.Lines) != 2 ||
		ev.Lines[0].Stream != "stderr" || ev.Lines[1].Stream != "stdout" {
		t.Fatalf("published %+v", calls)
	}

	f.onStop(stop("v1"))
	if n := len(sender.sentFrames()); n != 0 {
		t.Fatalf("unsubscribed with a viewer left")
	}
	f.onStop(stop("v2"))
	unsubs := sender.sentFrames()
	if len(unsubs) != 1 || unsubs[0].typ != daemon.TypeCancel || unsubs[0].data.(daemon.Cancel).Command != subs[0].id || unsubs[0].connID != "c-1" {
		t.Fatalf("unsubscribe = %+v", unsubs)
	}
}

// A stop that lands while the subscribe is being sent, before its id is
// known, still cancels it once the id is.
func TestViewers_StopRacingSubscribeCancels(t *testing.T) {
	sender := newSender(map[string][]string{"org-1:rnr-1": {"c-1"}})
	f, _, _ := viewerForwarder(sender)
	sender.onCommand = func() { f.onStop(stop("v1")) }

	f.onListen(listen("v1"))
	subs, frames := sender.sent(daemon.TypeLogSubscribe), sender.sentFrames()
	if len(subs) != 1 || len(frames) != 1 || frames[0].typ != daemon.TypeCancel || frames[0].data.(daemon.Cancel).Command != subs[0].id {
		t.Fatalf("subscribes %+v, frames %+v", subs, frames)
	}
}

// A subscription that ended (its result came: the run finished, or the
// daemon refused) is reopened by the next listen.
func TestViewers_EndedSubscriptionReopened(t *testing.T) {
	sender := newSender(map[string][]string{"org-1:rnr-1": {"c-1"}})
	f, _, _ := viewerForwarder(sender)

	f.onListen(listen("v1"))
	f.onListen(listen("v1"))
	if n := len(sender.sent(daemon.TypeLogSubscribe)); n != 1 {
		t.Fatalf("refresh resubscribed: %d", n)
	}
	sub := sender.sent(daemon.TypeLogSubscribe)[0]
	sub.cmd.OnResult(nil, errResult(daemon.ErrorCodeNotFound, "no such execution"))
	f.onListen(listen("v1"))
	if n := len(sender.sent(daemon.TypeLogSubscribe)); n != 2 {
		t.Fatalf("subscribes after the result = %d, want 2", n)
	}
}

// A daemon reconnect lands a fresh connection without subscriptions: the
// next keepalive listen subscribes there, even with the lease still live.
func TestViewers_DaemonReconnectResubscribes(t *testing.T) {
	sender := newSender(map[string][]string{"org-1:rnr-1": {"c-1"}})
	f, clk, _ := viewerForwarder(sender)

	f.onListen(listen("v1"))
	sender.setConns("org-1:rnr-1", "c-2")
	clk.Advance(30 * time.Second)
	f.onListen(listen("v1"))

	subs := sender.sent(daemon.TypeLogSubscribe)
	if len(subs) != 2 || subs[1].connID != "c-2" {
		t.Fatalf("subscribes = %+v", subs)
	}
	// The old connection is gone, so nothing is sent to it.
	if n := len(sender.framesOf(daemon.TypeCancel)); n != 0 {
		t.Fatalf("unsubscribed a dead connection")
	}
}

func TestViewers_ExpirySweepUnsubscribes(t *testing.T) {
	sender := newSender(map[string][]string{"org-1:rnr-1": {"c-1"}})
	f, clk, _ := viewerForwarder(sender)

	f.onListen(listen("v1"))
	clk.Advance(80 * time.Second)
	f.onListen(listen("v1")) // keepalive refresh
	clk.Advance(30 * time.Second)
	f.sweepOnce()
	if n := len(sender.framesOf(daemon.TypeCancel)); n != 0 {
		t.Fatalf("refreshed lease swept")
	}
	clk.Advance(DefaultViewerExpiry)
	f.sweepOnce()
	if n := len(sender.framesOf(daemon.TypeCancel)); n != 1 {
		t.Fatalf("unsubscribes after expiry = %d, want 1", n)
	}
}

func TestViewers_OfflineRunnerTracksNothing(t *testing.T) {
	sender := newSender(map[string][]string{})
	f, _, _ := viewerForwarder(sender)
	f.onListen(listen("v1"))
	if len(sender.sent("")) != 0 || len(f.viewers) != 0 {
		t.Fatalf("offline runner: commands %v, viewers %v", sender.sent(""), f.viewers)
	}
}

// A runner with several daemons: a running run's log commands go to the
// daemon that reported it, not the newest one.
func TestLogRouting_OwningConnection(t *testing.T) {
	sender := newSender(map[string][]string{"org-1:rnr-1": {"c-new", "c-old"}})
	f := newForwarder(sender, &pubrec.Publisher{})

	_ = f.OnInbound(frame(daemon.TypeExecutionUpdate, "c-old", daemon.ExecutionUpdate{
		Seq: 1, ExecutionID: "exe-9", Status: daemon.ExecutionStatusRunning}))
	replay := msg.LogReplayCmd{OrgID: "org-1", RunnerID: "rnr-1", ExecutionID: "exe-9", RequestID: "r"}
	f.onReplay(replay)
	f.onReplay(msg.LogReplayCmd{OrgID: "org-1", RunnerID: "rnr-1", ExecutionID: "exe-other", RequestID: "r"})
	// Another runner reporting the same id doesn't take the run over.
	f.noteOwner("org-1", "rnr-2", "c-x", "exe-9")
	f.onReplay(replay)

	sender.setConns("org-1:rnr-1", "c-new")
	f.pruneOwners()
	if got := connsOf(sender.sent("")); !slices.Equal(got, []string{"c-old", "c-new", "c-old"}) {
		t.Fatalf("sent to %v", got)
	}
	if len(f.owners) != 0 {
		t.Errorf("owners not pruned: %v", f.owners)
	}
}

// A finished run's log stays on the daemon that ran it: its recorded
// connection, then a reconnect of the same install, and nowhere once that
// daemon is gone.
func TestLogRouting_FinishedRunUsesRecordedDaemon(t *testing.T) {
	sender := newSender(map[string][]string{"org-1:rnr-1": {"c-new", "c-old"}})
	sender.fps = map[string]string{"c-new": "fp-new", "c-old": "fp-old"}
	f := newForwarder(sender, &pubrec.Publisher{})
	_ = f.OnInbound(frame(daemon.TypeExecutionUpdate, "c-old", finished("succeeded", new(false))))
	ran := msg.RunDaemon{ConnectionID: "c-old", Fingerprint: "fp-old"}
	replay := msg.LogReplayCmd{OrgID: "org-1", RunnerID: "rnr-1", ExecutionID: "exe-1", RequestID: "r", Daemon: ran}

	f.onReplay(replay)
	sender.setConns("org-1:rnr-1", "c-old2", "c-new")
	sender.fps["c-old2"] = "fp-old"
	f.onReplay(replay)
	f.onSearch(msg.LogSearchCmd{OrgID: "org-1", RunnerID: "rnr-1", ExecutionID: "exe-1", RequestID: "s", Query: "x", Daemon: ran})
	sender.setConns("org-1:rnr-1", "c-new")
	f.onReplay(replay)
	f.onListen(msg.LogListenCmd{OrgID: "org-1", RunnerID: "rnr-1", ExecutionID: "exe-1", ViewerID: "v", Daemon: ran})

	if got := connsOf(sender.sent("")); !slices.Equal(got, []string{"c-old", "c-old2", "c-old2"}) {
		t.Fatalf("sent to %v", got)
	}
}

func connsOf(cmds []sentCommand) []string {
	var out []string
	for _, c := range cmds {
		out = append(out, c.connID)
	}
	return out
}

func frameConns(frames []sentFrame) []string {
	var out []string
	for _, f := range frames {
		out = append(out, f.connID)
	}
	return out
}

var _ wsserver.Sender = (*fakeSender)(nil)

// Two orgs' runs may share an ID: each keeps its own subscription, and one
// org's viewers leaving never ends the other's.
func TestViewers_KeyedByOrg(t *testing.T) {
	sender := newSender(map[string][]string{"org-1:rnr-1": {"c-1"}, "org-2:rnr-2": {"c-2"}})
	f, _, _ := viewerForwarder(sender)
	other := msg.LogListenCmd{OrgID: "org-2", RunnerID: "rnr-2", ExecutionID: "exe-A", ViewerID: "v2"}

	f.onListen(listen("v1"))
	f.onListen(other)
	if got := connsOf(sender.sent(daemon.TypeLogSubscribe)); !slices.Equal(got, []string{"c-1", "c-2"}) {
		t.Fatalf("subscribes went to %v, want one per org", got)
	}
	if n := len(sender.framesOf(daemon.TypeCancel)); n != 0 {
		t.Fatalf("org-2's listen ended org-1's subscription")
	}
	f.onStop(msg.LogStopCmd{OrgID: "org-2", RunnerID: "rnr-2", ExecutionID: "exe-A", ViewerID: "v2"})
	if got := frameConns(sender.framesOf(daemon.TypeCancel)); !slices.Equal(got, []string{"c-2"}) {
		t.Fatalf("unsubscribes went to %v, want only org-2's", got)
	}
}
