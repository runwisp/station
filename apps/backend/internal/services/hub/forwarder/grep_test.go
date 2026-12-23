package forwarder

import (
	"slices"
	"testing"
	"time"

	"github.com/runwisp/station-backend/internal/logquery"
	"github.com/runwisp/station-backend/internal/msg"
	"github.com/runwisp/station-backend/internal/platform/wire"
	"github.com/runwisp/station-backend/internal/protocol/daemon"
	"github.com/runwisp/station-backend/internal/services/hub/wsserver"
	"github.com/runwisp/station-backend/internal/testutil/pubrec"
)

func grepCmd() msg.LogGrepCmd {
	return msg.LogGrepCmd{
		RequestID: "q-1", OrgID: "org-1", RunnerID: "rnr-1", ConnectionID: "c-1",
		Terms:   []logquery.Term{{Parts: []string{"boom"}, WordStart: true, WordEnd: true}},
		TaskIDs: []string{"t-1"}, TaskNames: []string{"web"},
		MaxHits: 500, Timeout: 30 * time.Second,
	}
}

func grepEvents(t *testing.T, pub *pubrec.Publisher) []msg.LogGrepEvent {
	t.Helper()
	var out []msg.LogGrepEvent
	for _, c := range pub.Events() {
		if c.Topic != msg.TopicLogGrepEvents("q-1") {
			t.Fatalf("published on %q", c.Topic)
		}
		out = append(out, c.Payload.(msg.LogGrepEvent))
	}
	return out
}

// A grep streams each hits frame as an event and ends with a Done event
// carrying the daemon's result.
func TestGrep_FramesThenResult(t *testing.T) {
	sender := newSender(map[string][]string{"org-1:rnr-1": {"c-1"}})
	pub := &pubrec.Publisher{}
	f := newForwarder(sender, pub)

	f.onGrepMsg(grepMsg{LogGrepCmd: grepCmd()})
	cmds := sender.sent(daemon.TypeLogSearch)
	if len(cmds) != 1 || cmds[0].connID != "c-1" || cmds[0].cmd.Timeout != -1 {
		t.Fatalf("commands = %+v", cmds)
	}
	d := cmds[0].cmd.Data.(daemon.LogSearch)
	if d.TimeoutMs != 30000 || d.MaxHits != 500 || len(d.Terms) != 1 || d.Terms[0].Start != daemon.TermAnchorWord || !slices.Equal(d.TaskIds, []string{"t-1"}) || !slices.Equal(d.TaskNames, []string{"web"}) {
		t.Fatalf("log:search = %+v", d)
	}
	cmds[0].cmd.OnFrame(daemon.TypeLogSearchHits, mustRaw(daemon.LogSearchHits{
		Hits:     []daemon.LogSearchHit{{ExecutionID: "exe-1", Line: &daemon.LogLine{N: 4, Text: "boom"}}, {ExecutionID: "exe-2"}},
		Progress: &daemon.LogSearchProgress{RunsScanned: 1, RunsTotal: 3},
	}))
	cmds[0].cmd.OnResult(okResult(daemon.LogSearchResult{Progress: &daemon.LogSearchProgress{RunsScanned: 3, RunsTotal: 3}, Stopped: daemon.LogSearchStopDone}), nil)

	evs := grepEvents(t, pub)
	if len(evs) != 2 {
		t.Fatalf("events = %+v", evs)
	}
	if h := evs[0]; h.Done || len(h.Hits) != 1 || h.Hits[0].Line.N != 4 || h.Progress.RunsScanned != 1 || h.RunnerID != "rnr-1" {
		t.Fatalf("hits event = %+v", h)
	}
	if e := evs[1]; !e.Done || e.Stopped != "done" || e.Progress.RunsScanned != 3 || e.Err != "" || e.ConnectionID != "c-1" {
		t.Fatalf("done event = %+v", e)
	}
}

// A cancel sends cancel and stops forwarding the grep's frames and
// result.
func TestGrep_Cancel(t *testing.T) {
	sender := newSender(map[string][]string{"org-1:rnr-1": {"c-1"}})
	pub := &pubrec.Publisher{}
	f := newForwarder(sender, pub)

	f.onGrepMsg(grepMsg{LogGrepCmd: grepCmd()})
	cmd := sender.sent(daemon.TypeLogSearch)[0]
	f.onGrepMsg(grepMsg{LogGrepCmd: msg.LogGrepCmd{RequestID: "q-1", OrgID: "org-1", RunnerID: "rnr-1"}, Cancel: true})

	frames := sender.sentFrames()
	if len(frames) != 1 || frames[0].typ != daemon.TypeCancel || frames[0].data.(daemon.Cancel).Command != cmd.id {
		t.Fatalf("frames = %+v", frames)
	}
	cmd.cmd.OnFrame(daemon.TypeLogSearchHits, mustRaw(daemon.LogSearchHits{Hits: []daemon.LogSearchHit{{ExecutionID: "exe-1", Line: &daemon.LogLine{}}}}))
	cmd.cmd.OnResult(okResult(nil), nil)
	if evs := grepEvents(t, pub); len(evs) != 0 {
		t.Fatalf("forwarded after cancel: %+v", evs)
	}
}

// A grep that can't be sent (a daemon not this runner's) is answered with
// a failed Done event.
func TestGrep_NotSent(t *testing.T) {
	sender := newSender(map[string][]string{"org-1:rnr-1": {"c-1"}})
	pub := &pubrec.Publisher{}
	f := newForwarder(sender, pub)

	other := grepCmd()
	other.ConnectionID = "c-9" // not this runner's
	f.onGrep(other)

	evs := grepEvents(t, pub)
	if len(evs) != 1 || !evs[0].Done || evs[0].Err == "" {
		t.Fatalf("events = %+v", evs)
	}
	if n := len(sender.sent(daemon.TypeLogSearch)); n != 0 {
		t.Fatalf("sent %d log:search", n)
	}
	if len(f.greps) != 0 {
		t.Fatalf("greps left: %v", f.greps)
	}
}

// A connection that closes mid-grep ends it with a failed Done event.
func TestGrep_ConnectionClosed(t *testing.T) {
	sender := newSender(map[string][]string{"org-1:rnr-1": {"c-1"}})
	pub := &pubrec.Publisher{}
	f := newForwarder(sender, pub)
	f.onGrep(grepCmd())
	sender.sent(daemon.TypeLogSearch)[0].cmd.OnResult(nil, wsserver.ErrConnectionClosed)
	if evs := grepEvents(t, pub); len(evs) != 1 || !evs[0].Done || evs[0].Err == "" {
		t.Fatalf("events = %+v", evs)
	}
}

// Both payloads of the shared topic decode into grepMsg.
func TestGrepMsgDecodesBothPayloads(t *testing.T) {
	raw, _ := wire.Encode(grepCmd())
	var m grepMsg
	if err := wire.Decode(raw, &m); err != nil || m.Cancel || m.ConnectionID != "c-1" || len(m.Terms) != 1 {
		t.Fatalf("command decoded as %+v (%v)", m, err)
	}
	raw, _ = wire.Encode(msg.LogGrepCancel{RequestID: "q-1", OrgID: "org-1", RunnerID: "rnr-1", Cancel: true})
	m = grepMsg{}
	if err := wire.Decode(raw, &m); err != nil || !m.Cancel || m.RequestID != "q-1" || m.RunnerID != "rnr-1" {
		t.Fatalf("cancel decoded as %+v (%v)", m, err)
	}
}

// A daemon sending past the search's hit cap gets the rest dropped and its
// search cancelled; the Done event says which cap ended it.
func TestGrep_CapsHits(t *testing.T) {
	sender := newSender(map[string][]string{"org-1:rnr-1": {"c-1"}})
	pub := &pubrec.Publisher{}
	f := newForwarder(sender, pub)
	cmd := grepCmd()
	cmd.MaxHits = 2
	f.onGrep(cmd)
	sc := sender.sent(daemon.TypeLogSearch)[0]
	hit := daemon.LogSearchHit{ExecutionID: "exe-1", Line: &daemon.LogLine{N: 1, Text: "boom"}}
	sc.cmd.OnFrame(daemon.TypeLogSearchHits, mustRaw(daemon.LogSearchHits{Hits: []daemon.LogSearchHit{hit, hit, hit}}))
	sc.cmd.OnFrame(daemon.TypeLogSearchHits, mustRaw(daemon.LogSearchHits{Hits: []daemon.LogSearchHit{hit}}))
	sc.cmd.OnResult(okResult(daemon.LogSearchResult{Stopped: daemon.LogSearchStopCancelled}), nil)

	total := 0
	evs := grepEvents(t, pub)
	for _, ev := range evs {
		total += len(ev.Hits)
	}
	if total != 2 || evs[len(evs)-1].Stopped != string(daemon.LogSearchStopMaxHits) {
		t.Fatalf("forwarded %d hits, events %+v", total, evs)
	}
	if frames := sender.framesOf(daemon.TypeCancel); len(frames) != 1 || frames[0].data.(daemon.Cancel).Command != sc.id {
		t.Fatalf("cancels = %+v", frames)
	}
}
