package forwarder

import (
	"encoding/json"
	"slices"

	"github.com/runwisp/station-backend/internal/msg"
	"github.com/runwisp/station-backend/internal/protocol/daemon"
	"github.com/runwisp/station-backend/internal/services/hub/wsserver"
)

// grepKey names one daemon's part of an org-wide log search.
type grepKey struct{ requestID, connID string }

// grepEntry is a many-run log:search in flight, from its command until its result or
// the search's cancel. id is set once the command is queued. A frame or
// result whose entry is gone (cancelled) is not forwarded: nobody listens.
type grepEntry struct {
	orgID, runnerID string
	id              string
	// maxHits and maxBytes cap what is forwarded, whatever the daemon sends;
	// hits and bytes count it. stopped names the cap that ended it.
	maxHits, maxBytes int
	hits, bytes       int
	stopped           daemon.LogSearchStop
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
	g := &grepEntry{orgID: cmd.OrgID, runnerID: cmd.RunnerID, maxHits: maxSearchHits, maxBytes: maxReplayBytes}
	if cmd.MaxHits > 0 {
		g.maxHits = min(cmd.MaxHits, maxSearchHits)
	}
	if cmd.MaxBytes > 0 {
		g.maxBytes = min(cmd.MaxBytes, maxReplayBytes)
	}
	f.mu.Lock()
	f.greps[key] = g
	f.mu.Unlock()
	id, err := f.sender.Command(cmd.ConnectionID, wsserver.Command{
		Type:    daemon.TypeLogSearch,
		Data:    buildGrep(cmd),
		Timeout: -1, // ends with its result: done, a cap, its own timeout, or cancelled
		OnFrame: func(typ string, data json.RawMessage) {
			var batch daemon.LogSearchHits
			if typ != daemon.TypeLogSearchHits || json.Unmarshal(data, &batch) != nil {
				return
			}
			hits, live := f.grepTake(cmd.ConnectionID, key, g, toGrepHits(batch.Hits))
			if !live {
				return
			}
			f.publishResponse(topic, msg.LogGrepEvent{
				RunnerID: cmd.RunnerID, ConnectionID: cmd.ConnectionID,
				Hits: hits, Progress: toGrepProgress(batch.Progress),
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
				f.mu.Lock()
				if g.stopped != "" {
					ev.Stopped = string(g.stopped) // the station's cap, not the cancel it sent
				}
				f.mu.Unlock()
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
	// Gone (or already done: a cancel is then ignored), or a cap hit before
	// the id was known, when grepTake could not send the cancel itself.
	cancelled := f.greps[key] != g || g.stopped != ""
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

// grepTake keeps the hits that fit g's caps and reports whether g is still
// in flight. The first hit past a cap ends the daemon's search with a cancel.
func (f *Forwarder) grepTake(connID string, key grepKey, g *grepEntry, hits []msg.LogGrepHit) ([]msg.LogGrepHit, bool) {
	f.mu.Lock()
	if f.greps[key] != g {
		f.mu.Unlock()
		return nil, false
	}
	capped := g.stopped != ""
	kept := hits[:0]
	for _, h := range hits {
		n := grepHitBytes(h)
		switch {
		case g.stopped != "":
		case g.hits >= g.maxHits:
			g.stopped = daemon.LogSearchStopMaxHits
		case g.bytes+n > g.maxBytes:
			g.stopped = daemon.LogSearchStopMaxBytes
		default:
			g.hits, g.bytes = g.hits+1, g.bytes+n
			kept = append(kept, h)
		}
	}
	id, cancel := g.id, !capped && g.stopped != ""
	f.mu.Unlock()
	if cancel && id != "" {
		f.cancel(connID, id)
	}
	return kept, true
}

// grepHitBytes is the text a hit carries, context lines included.
func grepHitBytes(h msg.LogGrepHit) int {
	n := len(h.Line.Text)
	for _, l := range h.Before {
		n += len(l.Text)
	}
	for _, l := range h.After {
		n += len(l.Text)
	}
	return n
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
