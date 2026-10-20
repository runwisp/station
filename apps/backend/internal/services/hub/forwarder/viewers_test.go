package forwarder

import (
	"slices"
	"testing"
	"time"

	"github.com/runwisp/station-backend/internal/msg"
	"github.com/runwisp/station-backend/internal/platform/timex"
	"github.com/runwisp/station-backend/internal/protocol/daemon"
	"github.com/runwisp/station-backend/internal/services/hub/wsserver"
)

func listen(viewer string) msg.LogListenCmd {
	return msg.LogListenCmd{OrgID: "org-1", RunnerID: "rnr-1", ExecutionID: "exe-A", ViewerID: viewer, FromLine: 40}
}

func stop(viewer string) msg.LogStopCmd {
	return msg.LogStopCmd{OrgID: "org-1", RunnerID: "rnr-1", ExecutionID: "exe-A", ViewerID: viewer}
}

func viewerForwarder(sender *fakeSender) (*Forwarder, *timex.FakeClock, *recPublisher) {
	clk := timex.NewFake()
	pub := &recPublisher{}
	return New(Deps{QueuePublisher: &recPublisher{}, Sender: sender, Publisher: pub, Logger: discardLogger(), Clock: clk}), clk, pub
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
	calls := pub.snapshot()
	ev, ok := calls[0].payload.(msg.ExecutionLogEvent)
	if len(calls) != 1 || !ok || calls[0].topic != msg.TopicExecutionLog || len(ev.Lines) != 2 ||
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

