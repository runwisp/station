package forwarder

import (
	"encoding/json"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/runwisp/station-backend/internal/msg"
	"github.com/runwisp/station-backend/internal/protocol/daemon"
	"github.com/runwisp/station-backend/internal/services/hub/wsserver"
)

// publishLines forwards one log:lines frame of a live subscription as a
// single event: one bus publish (and one SSE fanout) per burst. A gap (lines
// the daemon dropped under backpressure) is only logged; the console
// backfills missing lines from the replay endpoint.
func (f *Forwarder) publishLines(orgID, executionID string, data json.RawMessage) {
	var batch daemon.LogLines
	if err := json.Unmarshal(data, &batch); err != nil {
		f.logger.Warn("forwarder: bad log:lines", "executionId", executionID, "err", err)
		return
	}
	if batch.Gap != nil {
		f.logger.Debug("forwarder: log lines dropped by the daemon", "executionId", executionID,
			"from", batch.Gap.From, "to", batch.Gap.To)
	}
	if len(batch.Lines) == 0 {
		return
	}
	if !f.spendLiveLog(orgID, len(data)) {
		f.logger.Debug("forwarder: org over its live log budget, lines dropped", "orgId", orgID, "executionId", executionID)
		return
	}
	ev := msg.ExecutionLogEvent{OrgID: orgID, ExecutionID: executionID, Lines: toLines(batch.Lines)}
	ctx, cancel := f.pubCtx()
	defer cancel()
	if err := f.publisher.Publish(ctx, msg.TopicExecutionLog, ev); err != nil {
		f.logger.Warn("forwarder: publish log", "executionId", executionID, "err", err)
	}
}

// liveLogBytesPerSecond is how much live log text one org's daemons may
// push per second. Every org's lines share one topic and its subscriber's
// mailbox, so one org's flood would make the others' lines drop. Past it
// lines are dropped; the console backfills them from the replay endpoint.
const liveLogBytesPerSecond = 2 << 20

type logBudget struct {
	since time.Time
	bytes int
}

// spendLiveLog charges n bytes to orgID's live log budget for the current
// second and reports whether they fit.
func (f *Forwarder) spendLiveLog(orgID string, n int) bool {
	return f.spend(&f.liveLog, orgID, n, liveLogBytesPerSecond)
}

// spend charges n to orgID's budget in *budgets for the current second and
// reports whether it fits under limit.
func (f *Forwarder) spend(budgets *map[string]*logBudget, orgID string, n, limit int) bool {
	now := f.clock.Now()
	f.mu.Lock()
	defer f.mu.Unlock()
	if *budgets == nil {
		*budgets = map[string]*logBudget{}
	}
	b := (*budgets)[orgID]
	if b == nil || now.Sub(b.since) >= time.Second {
		b = &logBudget{since: now}
		(*budgets)[orgID] = b
	}
	if b.bytes+n > limit {
		return false
	}
	b.bytes += n
	return true
}

// A replay page keeps at most maxReplayLines lines and maxReplayBytes of
// text, whatever the daemon sends: the page sits in hub memory until the
// result comes, and the daemon isn't trusted to honour the limit. 5000
// matches the REST endpoint's limit ceiling.
const (
	maxReplayLines = 5000
	maxReplayBytes = 8 << 20
)

// onReplay reads one bounded page with a log:subscribe that doesn't follow,
// and answers the request with its lines once the result came.
func (f *Forwarder) onReplay(cmd msg.LogReplayCmd) {
	if cmd.RequestID == "" {
		return
	}
	connID, ok := f.execConn(cmd.OrgID, cmd.RunnerID, cmd.ExecutionID, cmd.Daemon)
	if !ok {
		return // the daemon holding the log is not connected
	}
	limit := maxReplayLines
	if cmd.Limit > 0 && cmd.Limit < maxReplayLines {
		limit = int(cmd.Limit)
	}
	var (
		mu    sync.Mutex
		lines = []msg.LogLine{}
		size  int
		full  bool // a line was dropped: the page isn't the log's end
	)
	_, err := f.sender.Command(connID, wsserver.Command{
		Type: daemon.TypeLogSubscribe,
		Data: daemon.LogSubscribe{ExecutionID: cmd.ExecutionID, FromLine: cmd.FromLine, Limit: int64(limit)},
		OnFrame: func(typ string, data json.RawMessage) {
			var batch daemon.LogLines
			if typ != daemon.TypeLogLines || json.Unmarshal(data, &batch) != nil {
				return
			}
			mu.Lock()
			defer mu.Unlock()
			for _, l := range toLines(batch.Lines) {
				if full = full || len(lines) >= limit || size+len(l.Text) > maxReplayBytes; full {
					return
				}
				size += len(l.Text)
				lines = append(lines, l)
			}
		},
		OnResult: func(data json.RawMessage, err error) {
			ev := msg.LogReplayChunkEvent{RequestID: cmd.RequestID, OrgID: cmd.OrgID, ExecutionID: cmd.ExecutionID}
			if err != nil {
				ev.Error = err.Error()
			} else {
				var r daemon.LogSubscribeResult
				_ = json.Unmarshal(data, &r)
				mu.Lock()
				ev.Lines, ev.Final = lines, r.Stopped == daemon.LogSubscribeStopDone && !full
				mu.Unlock()
			}
			f.publishResponse(msg.TopicExecutionLogResponse(cmd.RequestID), ev)
		},
	})
	if err != nil {
		f.logger.Warn("forwarder: log replay", "connId", connID, "err", err)
	}
}

func (f *Forwarder) onSearch(cmd msg.LogSearchCmd) {
	if cmd.RequestID == "" {
		return
	}
	connID, ok := f.execConn(cmd.OrgID, cmd.RunnerID, cmd.ExecutionID, cmd.Daemon)
	if !ok {
		return // the daemon holding the log is not connected
	}
	limit := maxSearchHits
	if cmd.Limit > 0 && cmd.Limit < maxSearchHits {
		limit = int(cmd.Limit)
	}
	var (
		mu   sync.Mutex
		hits = []msg.LogLine{}
		size int
		full bool // a hit was dropped: the page ends at the last one kept
	)
	_, err := f.sender.Command(connID, wsserver.Command{
		Type: daemon.TypeLogSearch,
		Data: runSearch(cmd, limit),
		OnFrame: func(typ string, data json.RawMessage) {
			var batch daemon.LogSearchHits
			if typ != daemon.TypeLogSearchHits || json.Unmarshal(data, &batch) != nil {
				return
			}
			mu.Lock()
			defer mu.Unlock()
			for _, h := range batch.Hits {
				if h.Line == nil {
					continue
				}
				if full = full || len(hits) >= limit || size+len(h.Line.Text) > maxReplayBytes; full {
					return
				}
				size += len(h.Line.Text)
				hits = append(hits, toLine(*h.Line))
			}
		},
		OnResult: func(data json.RawMessage, err error) {
			ev := msg.LogSearchChunkEvent{RequestID: cmd.RequestID, OrgID: cmd.OrgID, ExecutionID: cmd.ExecutionID, Hits: []msg.LogLine{}}
			if err != nil {
				ev.Error = err.Error()
			} else {
				var r daemon.LogSearchResult
				_ = json.Unmarshal(data, &r)
				mu.Lock()
				ev.Hits, ev.NextLine, ev.Exhausted = hits, r.NextLine, r.Stopped == daemon.LogSearchStopDone
				if full && len(hits) > 0 {
					// Resume after the last hit kept, so the dropped ones come next.
					ev.NextLine, ev.Exhausted = hits[len(hits)-1].N+1, false
				}
				mu.Unlock()
			}
			f.publishResponse(msg.TopicExecutionLogSearchResponse(cmd.RequestID), ev)
		},
	})
	if err != nil {
		f.logger.Warn("forwarder: log search", "connId", connID, "err", err)
	}
}

