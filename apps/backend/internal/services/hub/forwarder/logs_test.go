package forwarder

import (
	"encoding/json"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/runwisp/station-backend/internal/msg"
	"github.com/runwisp/station-backend/internal/platform/timex"
	"github.com/runwisp/station-backend/internal/protocol/daemon"
	"github.com/runwisp/station-backend/internal/services/hub/wsserver"
	"github.com/runwisp/station-backend/internal/testutil/pubrec"
)

func mustRaw(v any) json.RawMessage {
	raw, _ := json.Marshal(v)
	return raw
}

// A replay is a log:subscribe that doesn't follow; its lines are answered
// as one page once the result came.
func TestReplay_PageFromSubscription(t *testing.T) {
	sender := newSender(map[string][]string{"org-1:rnr-1": {"c-1"}})
	pub := &pubrec.Publisher{}
	f := newForwarder(sender, pub)

	f.onReplay(msg.LogReplayCmd{OrgID: "org-1", RunnerID: "rnr-1", ExecutionID: "exe-1", RequestID: "req-1", FromLine: 10, Limit: 2})
	subs := sender.sent(daemon.TypeLogSubscribe)
	if len(subs) != 1 {
		t.Fatalf("subscribes = %d", len(subs))
	}
	if d := subs[0].cmd.Data.(daemon.LogSubscribe); d.Follow || d.FromLine != 10 || d.Limit != 2 {
		t.Fatalf("subscribe = %+v", d)
	}
	subs[0].cmd.OnFrame(daemon.TypeLogLines, mustRaw(daemon.LogLines{Lines: []daemon.LogLine{{N: 10, Text: "a"}}}))
	subs[0].cmd.OnFrame(daemon.TypeLogLines, mustRaw(daemon.LogLines{Lines: []daemon.LogLine{{N: 11, Text: "b"}}}))
	subs[0].cmd.OnResult(okResult(daemon.LogSubscribeResult{NextLine: 12, Stopped: daemon.LogSubscribeStopDone}), nil)

	calls := pub.Events()
	ev, ok := calls[0].Payload.(msg.LogReplayChunkEvent)
	if len(calls) != 1 || !ok || calls[0].Topic != msg.TopicExecutionLogResponse("req-1") ||
		len(ev.Lines) != 2 || !ev.Final || ev.Error != "" {
		t.Fatalf("published %+v", calls)
	}
}

// A daemon sending more than the page asked for doesn't grow the page, and a
// cut page is never the run's end.
func TestReplay_PageBounded(t *testing.T) {
	sender := newSender(map[string][]string{"org-1:rnr-1": {"c-1"}})
	pub := &pubrec.Publisher{}
	f := newForwarder(sender, pub)
	f.onReplay(msg.LogReplayCmd{OrgID: "org-1", RunnerID: "rnr-1", ExecutionID: "exe-1", RequestID: "req-1", Limit: 3})
	sub := sender.sent(daemon.TypeLogSubscribe)[0]
	for i := range 5 {
		sub.cmd.OnFrame(daemon.TypeLogLines, mustRaw(daemon.LogLines{Lines: []daemon.LogLine{{N: int64(i), Text: "x"}, {N: int64(i), Text: "y"}}}))
	}
	sub.cmd.OnResult(okResult(daemon.LogSubscribeResult{Stopped: daemon.LogSubscribeStopDone}), nil)
	if ev := pub.Events()[0].Payload.(msg.LogReplayChunkEvent); len(ev.Lines) != 3 || ev.Final {
		t.Fatalf("lines = %d, final = %v; want 3 lines, not final", len(ev.Lines), ev.Final)
	}

	// No limit asks the daemon for the most a page holds.
	f.onReplay(msg.LogReplayCmd{OrgID: "org-1", RunnerID: "rnr-1", ExecutionID: "exe-1", RequestID: "req-2"})
	if d := sender.sent(daemon.TypeLogSubscribe)[1].cmd.Data.(daemon.LogSubscribe); d.Limit != maxReplayLines {
		t.Fatalf("limit = %d, want %d", d.Limit, maxReplayLines)
	}
}

func TestReplay_RefusalAnswered(t *testing.T) {
	sender := newSender(map[string][]string{"org-1:rnr-1": {"c-1"}})
	pub := &pubrec.Publisher{}
	f := newForwarder(sender, pub)
	f.onReplay(msg.LogReplayCmd{OrgID: "org-1", RunnerID: "rnr-1", ExecutionID: "exe-1", RequestID: "req-1"})
	sender.sent(daemon.TypeLogSubscribe)[0].cmd.OnResult(nil, wsserver.ErrCommandTimeout)
	if ev := pub.Events()[0].Payload.(msg.LogReplayChunkEvent); ev.Error == "" || len(ev.Lines) != 0 || ev.Final {
		t.Fatalf("event = %+v", ev)
	}
}

func TestSearch_Result(t *testing.T) {
	sender := newSender(map[string][]string{"org-1:rnr-1": {"c-1"}})
	pub := &pubrec.Publisher{}
	f := newForwarder(sender, pub)
	f.onSearch(msg.LogSearchCmd{OrgID: "org-1", RunnerID: "rnr-1", ExecutionID: "exe-1", RequestID: "s-1", Query: "boom", Regex: true, Limit: 2, FromLine: 3})
	cmds := sender.sent(daemon.TypeLogSearch)
	if d := cmds[0].cmd.Data.(daemon.LogSearch); d.Regex != "boom" || d.Terms != nil || d.ExecutionID != "exe-1" || d.MaxHits != 2 || d.FromLine != 3 || d.TimeoutMs != 4000 {
		t.Fatalf("search = %+v", d)
	}
	// Hits past the limit are dropped whatever the daemon sends, and the page
	// then resumes after the last one kept, even if the daemon says it's done.
	cmds[0].cmd.OnFrame(daemon.TypeLogSearchHits, mustRaw(daemon.LogSearchHits{Hits: []daemon.LogSearchHit{
		{ExecutionID: "exe-1", Line: &daemon.LogLine{N: 7, Text: "boom"}},
		{ExecutionID: "exe-1", Line: &daemon.LogLine{N: 9, Text: "boom"}},
		{ExecutionID: "exe-1", Line: &daemon.LogLine{N: 11, Text: "boom"}},
	}}))
	cmds[0].cmd.OnResult(okResult(daemon.LogSearchResult{Stopped: daemon.LogSearchStopDone}), nil)
	calls := pub.Events()
	ev := calls[0].Payload.(msg.LogSearchChunkEvent)
	if calls[0].Topic != msg.TopicExecutionLogSearchResponse("s-1") || len(ev.Hits) != 2 || ev.Hits[1].N != 9 || ev.NextLine != 10 || ev.Exhausted {
		t.Fatalf("event = %+v", ev)
	}
}

// A plain query is one literal term, case-folded unless caseSensitive.
func TestRunSearch_PlainQueryIsOneTerm(t *testing.T) {
	q := runSearch(msg.LogSearchCmd{Query: "Boom *"}, 10)
	if q.Regex != "" || len(q.Terms) != 1 || len(q.Terms[0].Parts) != 1 || q.Terms[0].Parts[0] != "boom *" || q.Terms[0].Start != daemon.TermAnchorAny || q.Terms[0].End != daemon.TermAnchorAny {
		t.Fatalf("search = %+v", q)
	}
	if q = runSearch(msg.LogSearchCmd{Query: "Boom", CaseSensitive: true}, 10); q.Terms[0].Parts[0] != "Boom" || !q.CaseSensitive {
		t.Fatalf("search = %+v", q)
	}
}

// An org past its live log budget for the second has its lines dropped;
// another org's still go out, and the budget comes back the next second.
func TestLiveLogBudgetPerOrg(t *testing.T) {
	pub := &pubrec.Publisher{}
	clk := timex.NewFake()
	f := New(Deps{QueuePublisher: &pubrec.Publisher{}, Sender: newSender(nil), Publisher: pub, Logger: slog.New(slog.DiscardHandler), Clock: clk})
	batch, _ := json.Marshal(daemon.LogLines{Lines: []daemon.LogLine{{Text: strings.Repeat("x", 1<<20)}}})
	for range 3 {
		f.publishLines("org-1", "exe-1", batch)
	}
	f.publishLines("org-2", "exe-2", batch)
	if n := len(pub.Events()); n != 2 { // org-1's first, org-2's
		t.Fatalf("published %d batches, want 2", n)
	}
	clk.Advance(time.Second)
	f.publishLines("org-1", "exe-1", batch)
	if n := len(pub.Events()); n != 3 {
		t.Fatalf("published %d batches after the second turned, want 3", n)
	}
}
