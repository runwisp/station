package forwarder

import (
	"encoding/json"
	"strings"
	"sync"
	"time"

	"github.com/runwisp/station-backend/internal/msg"
	"github.com/runwisp/station-backend/internal/protocol/daemon"
	"github.com/runwisp/station-backend/internal/services/hub/wsserver"
)

// publishLines forwards one log:lines frame of a live subscription as a
// single event: one bus publish (and one SSE fanout) per burst. A gap is lines
// that rotated out of the daemon's log before it could read them: they are
// gone from the daemon too, so no replay can fetch them again, and it is only
// logged. (Lines the station
// itself drops, past spendLiveLog, are different: the daemon still has them.)
func (f *Forwarder) publishLines(orgID, executionID string, data json.RawMessage) {
	var batch daemon.LogLines
	if err := json.Unmarshal(data, &batch); err != nil {
		f.logger.Warn("forwarder: bad log:lines", "executionId", executionID, "err", err)
		return
	}
	if batch.Gap != nil {
		f.logger.Debug("forwarder: log lines rotated away on the daemon", "executionId", executionID,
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
// lines are dropped here; the daemon still has them, so the console can fetch
// them again from the replay endpoint.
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

// A run's search keeps at most maxSearchHits hits (the REST endpoint's
// limit ceiling) and stops on the daemon after runSearchTimeout, inside the
// api's 5 s wait, so a slow scan still answers with where it got to.
const (
	maxSearchHits    = 1000
	runSearchTimeout = 4 * time.Second
)

// runSearch is the log:search of one run's log. A plain query is one term
// of one literal part: a substring match, case-folded unless caseSensitive.
func runSearch(cmd msg.LogSearchCmd, limit int) daemon.LogSearch {
	q := daemon.LogSearch{
		CaseSensitive: cmd.CaseSensitive,
		ExecutionID:   cmd.ExecutionID,
		FromLine:      cmd.FromLine,
		MaxHits:       limit,
		TimeoutMs:     int(runSearchTimeout.Milliseconds()),
	}
	switch {
	case cmd.Regex:
		q.Regex = cmd.Query
	case cmd.CaseSensitive:
		q.Terms = []daemon.LogSearchTerm{literalTerm(cmd.Query)}
	default:
		q.Terms = []daemon.LogSearchTerm{literalTerm(strings.ToLower(cmd.Query))}
	}
	return q
}

// literalTerm matches text anywhere on a line.
func literalTerm(text string) daemon.LogSearchTerm {
	return daemon.LogSearchTerm{Parts: []string{text}, Start: daemon.TermAnchorAny, End: daemon.TermAnchorAny}
}

func (f *Forwarder) publishResponse(topic string, ev any) {
	ctx, cancel := f.pubCtx()
	defer cancel()
	if err := f.publisher.Publish(ctx, topic, ev); err != nil {
		f.logger.Warn("forwarder: publish log response", "topic", topic, "err", err)
	}
}

func toLines(in []daemon.LogLine) []msg.LogLine {
	out := make([]msg.LogLine, len(in))
	for i, l := range in {
		out[i] = toLine(l)
	}
	return out
}

// toLine converts a wire log line. An unknown stream (a newer daemon)
// renders as stdout, the least surprising choice.
func toLine(l daemon.LogLine) msg.LogLine {
	stream := l.Stream
	switch stream {
	case daemon.LogStreamStdout, daemon.LogStreamStderr, daemon.LogStreamSystem:
	default:
		stream = daemon.LogStreamStdout
	}
	return msg.LogLine{N: l.N, Ts: l.Ts, Stream: string(stream), Text: l.Text, Continued: l.Continued, Truncated: l.Truncated}
}
