package sse

import (
	"context"
	"errors"
	"net/http"
	"sync"
	"time"

	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/msg"
	"github.com/runwisp/station-backend/internal/platform/wire"
	"github.com/runwisp/station-backend/internal/services/api/logreplay"
)

// runReplay emits the initial replay page (tail by default). It returns the
// highest line number written, whether the replay failed (so the caller can
// suppress the redundant waiting-for-daemon frame), and done=true when the
// stream is already finished (a terminal final page was emitted, or the
// client disconnected mid-write) so ServeHTTP must return immediately.
//
// On daemon errors or timeout we report not-done and let the caller fall
// through to the live tail: the user still gets new lines, and the console's
// on-demand fetcher backfills the rest. Lines are absolutely numbered, so any
// overlap with the live stream dedupes client-side.
func (h *Handler) runReplay(r *http.Request, w http.ResponseWriter, flusher http.Flusher, p streamParams, publishStop func()) (highestN int64, replayFailed bool, done bool) {
	highestN = -1
	if h.replay == nil {
		return highestN, false, false
	}

	writeStatus(w, flusher, p.executionID, statusReplayStarted, "")
	page, rerr := h.replay.Replay(r.Context(), logreplay.Input{
		OrgID:       p.orgID,
		RunnerID:    p.runnerID,
		ExecutionID: p.executionID,
		FromLine:    p.fromLine,
		Limit:       replayLimit,
	})
	if rerr != nil {
		replayFailed = true
		h.logger.Warn("sse: replay failed", "executionId", p.executionID, "err", rerr)
		// Surface the failure explicitly. A timeout (runner offline /
		// silent) maps to replay-timeout with a human detail; anything
		// else is replay-error. We still proceed to the live tail: the
		// console backfills via the on-demand fetcher.
		switch {
		case errors.Is(rerr, core.ErrRunnerOffline):
			writeStatus(w, flusher, p.executionID, statusReplayTimeout, "the runner is offline")
		case errors.Is(rerr, core.ErrRunDaemonOffline):
			writeStatus(w, flusher, p.executionID, statusReplayTimeout, "the daemon that ran this run is offline")
		case errors.Is(rerr, logreplay.ErrNoReply):
			writeStatus(w, flusher, p.executionID, statusReplayTimeout, "runner did not reply within 5s")
		default:
			writeStatus(w, flusher, p.executionID, statusReplayError, rerr.Error())
		}
	}
	// Distrust a daemon-claimed Final while the row is still active, but
	// ONLY for an EMPTY page: an old daemon answers a replay for an
	// execution it has never heard of (viewer attached before the dispatch
	// reached it) with empty+final, which would end this stream as
	// "terminal, fully read" on a run that hasn't started. A page carrying
	// lines for THIS execution can only come from the daemon that actually
	// ran it, so its Final=true is authoritative even when the org DB still
	// reads non-terminal (statewriter write lag racing the same event):
	// trusting it is what makes a near-instant task end live without a
	// refresh. Only downgrade on a positive not-terminal lookup; on lookup
	// error keep trusting the daemon.
	if page.Final && len(page.Lines) == 0 && h.status != nil {
		if st, serr := h.status.ExecutionStatus(r.Context(), p.orgID, p.runnerID, p.executionID); serr == nil && !st.IsTerminal() {
			h.logger.Info("sse: empty replay claimed final but run is still active, keeping stream open",
				"executionId", p.executionID, "status", string(st))
			page.Final = false
		}
	}
	if len(page.Lines) > 0 || page.Final {
		for _, l := range page.Lines {
			if l.N > highestN {
				highestN = l.N
			}
		}
		if !writeFrame(w, flusher, sseFrame{
			ExecutionID: p.executionID,
			Lines:       toSSELines(page.Lines),
			Final:       page.Final,
		}) {
			return highestN, replayFailed, true
		}
		if page.Final {
			// Replay only reports final on a terminal run whose page
			// reached the end: nothing more will ever arrive.
			writeStatus(w, flusher, p.executionID, statusTerminal, "")
			publishStop()
			return highestN, replayFailed, true
		}
	}
	return highestN, replayFailed, false
}

// streamLive runs the live-tail loop until the client disconnects, the
// execution goes terminal, or the broker channel closes. highestN seeds the
// overlap dedupe from the replay page; replayFailed suppresses the
// waiting-for-daemon frame (a replay-timeout/error frame is itself the waiting
// state, and clients render only the latest status frame).
func (h *Handler) streamLive(r *http.Request, w http.ResponseWriter, flusher http.Flusher, p streamParams, viewerCh <-chan msg.ExecutionLogEvent, terminalCh <-chan struct{}, highestN int64, replayFailed bool, publishStop func()) {
	// Replay done, run still active: we are now waiting on the daemon's live
	// tail. The first live line flips this to `live`. When the replay just
	// failed, the replay-timeout/replay-error frame IS the waiting state:
	// clients render the latest status frame, so following it with
	// waiting-for-daemon would instantly bury the warning the viewer needs
	// to see (and its Retry affordance).
	if !replayFailed {
		writeStatus(w, flusher, p.executionID, statusWaitingForDaemon, "")
	}

	t := &liveTail{h: h, r: r, w: w, flusher: flusher, p: p, viewerCh: viewerCh, highestN: highestN, publishStop: publishStop}
	t.listen()

	keepalive := time.NewTicker(h.keepalive)
	defer keepalive.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case ev, open := <-viewerCh:
			if !open || !t.forward(ev) {
				return
			}
		case <-terminalCh:
			t.finish("")
			return
		case <-keepalive.C:
			if !t.tick() {
				return
			}
		}
	}
}

// liveTail is one client's live log tail, after the replay page.
type liveTail struct {
	h           *Handler
	r           *http.Request
	w           http.ResponseWriter
	flusher     http.Flusher
	p           streamParams
	viewerCh    <-chan msg.ExecutionLogEvent
	publishStop func()
	// highestN is the last line the client has; live is set once the first
	// live line went out.
	highestN int64
	live     bool
}

// listen asks Hub to stream from the line after the last one the client
// has, so the daemon sends neither a gap nor the backlog the replay page
// already covered. Without a page, the client's own fromLine.
func (t *liveTail) listen() {
	cmd := t.p.listenCmd
	cmd.FromLine = t.p.fromLine
	if t.highestN >= 0 {
		cmd.FromLine = t.highestN + 1
	}
	if err := t.h.publisher.Publish(t.r.Context(), t.p.listenTopic, cmd); err != nil {
		t.h.logger.Warn("sse: publish log.listen", "executionId", t.p.executionID, "err", err)
	}
}

// forward writes one coalesced batch, dropping lines that overlap the
// replay page the client already has. False means the client is gone.
func (t *liveTail) forward(ev msg.ExecutionLogEvent) bool {
	lines := make([]sseLine, 0, len(ev.Lines))
	for _, l := range ev.Lines {
		if l.N <= t.highestN {
			continue // overlap with the replay page; client has it
		}
		t.highestN = l.N
		lines = append(lines, sseLine{
			N:         l.N,
			Ts:        l.Ts,
			Stream:    l.Stream,
			Text:      l.Text,
			Continued: l.Continued,
			Truncated: l.Truncated,
		})
	}
	if len(lines) == 0 {
		return true
	}
	// First live line: announce `live` before the log frame so the
	// dashboard swaps "waiting for runner" for the streaming view.
	if !t.live {
		t.live = true
		if !writeStatus(t.w, t.flusher, t.p.executionID, statusLive, "") {
			return false
		}
	}
	return writeFrame(t.w, t.flusher, sseFrame{ExecutionID: t.p.executionID, Lines: lines})
}

// tick runs on each keepalive. False means the stream is over (client gone,
// or the run finished).
func (t *liveTail) tick() bool {
	// Re-assert the listen so Hub's viewer lease stays fresh and,
	// after the daemon reconnects, the hub re-subscribes from where
	// this client is: the live tail resumes after a reconnect with no
	// user action. Best-effort: a lost re-publish is recovered by the
	// next tick.
	t.listen()
	// Backstop the lossy best-effort terminal event: an instant task that
	// finished before terminalCh was wired (or whose update event was
	// dropped after we went live) leaves this loop spinning on
	// heartbeats forever. One cheap status read per active viewer per
	// tick (only while a stream is open and non-terminal) catches it.
	// When terminal, emit the same terminal+final pair as terminalCh.
	if t.h.status != nil {
		if st, serr := t.h.status.ExecutionStatus(t.r.Context(), t.p.orgID, t.p.runnerID, t.p.executionID); serr == nil && st.IsTerminal() {
			t.finish(string(st))
			return false
		}
	}
	return writeStatus(t.w, t.flusher, t.p.executionID, statusHeartbeat, "") &&
		writeFrame(t.w, t.flusher, sseFrame{ExecutionID: t.p.executionID})
}

// finish ends the stream on a terminal execution. The terminal update and
// the log tail ride separate subscriptions, so the update can overtake the
// last lines the daemon sent before it; keep forwarding until the tail has
// been quiet for terminalTailSettle, then emit the terminal+final pair.
func (t *liveTail) finish(status string) {
	settle := time.NewTimer(terminalTailSettle)
	defer settle.Stop()
drain:
	for {
		select {
		case <-t.r.Context().Done():
			return
		case ev, open := <-t.viewerCh:
			if !open {
				break drain
			}
			if !t.forward(ev) {
				return
			}
			settle.Reset(terminalTailSettle)
		case <-settle.C:
			break drain
		}
	}
	writeStatus(t.w, t.flusher, t.p.executionID, statusTerminal, status)
	writeFrame(t.w, t.flusher, sseFrame{ExecutionID: t.p.executionID, Final: true})
	t.publishStop()
}

// subscribeTerminal watches the execution's update events and closes the
// returned channel once a terminal status is observed. With a nil updates
// conn (tests) the channel simply never fires.
func (h *Handler) subscribeTerminal(ctx context.Context, orgID, executionID string) (<-chan struct{}, context.CancelFunc) {
	subCtx, cancel := context.WithCancel(ctx)
	terminalCh := make(chan struct{})
	if h.updates == nil {
		return terminalCh, cancel
	}
	var once sync.Once
	err := h.updates.Subscribe(subCtx, msg.TopicExecutionUpdate(orgID, executionID), "", func(m core.InboundMessage) {
		var ev msg.ExecutionUpdateEvent
		if derr := wire.Decode(m.Data, &ev); derr != nil {
			h.logger.Warn("sse: bad run update", "executionId", executionID, "err", derr)
			return
		}
		if domain.ExecutionStatus(ev.Status).IsTerminal() {
			once.Do(func() { close(terminalCh) })
		}
	})
	if err != nil {
		h.logger.Warn("sse: subscribe run updates", "executionId", executionID, "err", err)
	}
	return terminalCh, cancel
}
