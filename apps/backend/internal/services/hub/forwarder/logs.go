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

// grepKey names one daemon's part of an org-wide log search.
type grepKey struct{ requestID, connID string }

// grepEntry is a many-run log:search in flight, from its command until its result or
// the search's cancel. id is set once the command is queued. A frame or
// result whose entry is gone (cancelled) is not forwarded: nobody listens.
type grepEntry struct {
	orgID, runnerID string
	id              string
}

// grepMsg is either payload of cmd.log.grep: a LogGrepCmd, or with Cancel
// set a LogGrepCancel, whose fields LogGrepCmd shares.
type grepMsg struct {
	msg.LogGrepCmd
	Cancel bool `json:"cancel"`
}

func (f *Forwarder) onGrepMsg(m grepMsg) {
	switch {
	case m.RequestID == "":
	case m.Cancel:
		f.cancelGreps(m.RequestID, m.OrgID, m.RunnerID)
	default:
		f.onGrep(m.LogGrepCmd)
	}
}

// onGrep sends a many-run log:search to the daemon the command names and forwards each
// hits frame and the result as LogGrepEvents. A command that can't be sent
// is answered with a Done event too, so the search never waits for it.
func (f *Forwarder) onGrep(cmd msg.LogGrepCmd) {
	topic := msg.TopicLogGrepEvents(cmd.RequestID)
	done := func(ev msg.LogGrepEvent) {
		ev.RunnerID, ev.ConnectionID, ev.Done = cmd.RunnerID, cmd.ConnectionID, true
		f.publishResponse(topic, ev)
	}
	if !slices.Contains(f.sender.RunnerConns(cmd.OrgID, cmd.RunnerID), cmd.ConnectionID) {
		done(msg.LogGrepEvent{Err: "the daemon is not connected"})
		return
	}
	key := grepKey{cmd.RequestID, cmd.ConnectionID}
	g := &grepEntry{orgID: cmd.OrgID, runnerID: cmd.RunnerID}
	f.mu.Lock()
	f.greps[key] = g
	f.mu.Unlock()
	id, err := f.sender.Command(cmd.ConnectionID, wsserver.Command{
		Type:    daemon.TypeLogSearch,
		Data:    buildGrep(cmd),
		Timeout: -1, // ends with its result: done, a cap, its own timeout, or cancelled
		OnFrame: func(typ string, data json.RawMessage) {
			var batch daemon.LogSearchHits
			if typ != daemon.TypeLogSearchHits || json.Unmarshal(data, &batch) != nil || !f.grepLive(key, g) {
				return
			}
			f.publishResponse(topic, msg.LogGrepEvent{
				RunnerID: cmd.RunnerID, ConnectionID: cmd.ConnectionID,
				Hits: toGrepHits(batch.Hits), Progress: toGrepProgress(batch.Progress),
			})
		},
		OnResult: func(data json.RawMessage, err error) {
			if !f.dropGrep(key, g) {
				return
			}
			var ev msg.LogGrepEvent
			if err != nil {
				ev.Err = err.Error()
			} else {
				var r daemon.LogSearchResult
				_ = json.Unmarshal(data, &r)
				ev.Progress, ev.Stopped = toGrepProgress(r.Progress), string(r.Stopped)
			}
			done(ev)
		},
	})
	if err != nil {
		f.dropGrep(key, g)
		done(msg.LogGrepEvent{Err: err.Error()})
		return
	}
	f.mu.Lock()
	g.id = id
	cancelled := f.greps[key] != g // or already done: a cancel is then ignored
	f.mu.Unlock()
	if cancelled {
		f.cancel(cmd.ConnectionID, id)
	}
}

// cancelGreps ends the runner's greps of a search: each daemon gets
// cancel, and their entries go so later frames are dropped.
func (f *Forwarder) cancelGreps(requestID, orgID, runnerID string) {
	type target struct{ connID, id string }
	var targets []target
	f.mu.Lock()
	for k, g := range f.greps {
		if k.requestID == requestID && g.orgID == orgID && g.runnerID == runnerID {
			delete(f.greps, k)
			targets = append(targets, target{k.connID, g.id})
		}
	}
	f.mu.Unlock()
	for _, t := range targets {
		if t.id != "" { // else onGrep sends it once the id is known
			f.cancel(t.connID, t.id)
		}
	}
}

func (f *Forwarder) grepLive(key grepKey, g *grepEntry) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.greps[key] == g
}

// dropGrep forgets g and reports whether it was still in flight.
func (f *Forwarder) dropGrep(key grepKey, g *grepEntry) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.greps[key] != g {
		return false
	}
	delete(f.greps, key)
	return true
}

// literalTerm matches text anywhere on a line.
func literalTerm(text string) daemon.LogSearchTerm {
	return daemon.LogSearchTerm{Parts: []string{text}, Start: daemon.TermAnchorAny, End: daemon.TermAnchorAny}
}

func termAnchor(word bool) daemon.TermAnchor {
	if word {
		return daemon.TermAnchorWord
	}
	return daemon.TermAnchorAny
}

func buildGrep(cmd msg.LogGrepCmd) daemon.LogSearch {
	terms := make([]daemon.LogSearchTerm, len(cmd.Terms))
	for i, t := range cmd.Terms {
		terms[i] = daemon.LogSearchTerm{Parts: t.Parts, Start: termAnchor(t.WordStart), End: termAnchor(t.WordEnd)}
	}
	return daemon.LogSearch{
		Terms:         terms,
		CaseSensitive: cmd.CaseSensitive,
		TaskIds:       cmd.TaskIDs,
		TaskNames:     cmd.TaskNames,
		Since:         cmd.Since,
		Until:         cmd.Until,
		Context:       cmd.Context,
		MaxHits:       cmd.MaxHits,
		MaxBytes:      cmd.MaxBytes,
		TimeoutMs:     int(cmd.Timeout.Milliseconds()),
	}
}

// toGrepHits converts wire hits, dropping any without a line.
func toGrepHits(in []daemon.LogSearchHit) []msg.LogGrepHit {
	out := make([]msg.LogGrepHit, 0, len(in))
	for _, h := range in {
		if h.Line == nil {
			continue
		}
		out = append(out, msg.LogGrepHit{
			ExecutionID: h.ExecutionID,
			Line:        toLine(*h.Line),
			Before:      toLines(h.Before),
			After:       toLines(h.After),
		})
	}
	return out
}

func toGrepProgress(p *daemon.LogSearchProgress) msg.LogGrepProgress {
	if p == nil {
		return msg.LogGrepProgress{}
	}
	return msg.LogGrepProgress{RunsScanned: p.RunsScanned, RunsTotal: p.RunsTotal, BytesScanned: p.BytesScanned}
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
