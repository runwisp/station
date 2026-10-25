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

	// listen asks Hub to stream from the line after the last one the client
	// has, so the daemon sends neither a gap nor the backlog the replay page
	// already covered. Without a page, the client's own fromLine.
	listen := func() {
		cmd := p.listenCmd
		cmd.FromLine = p.fromLine
		if highestN >= 0 {
			cmd.FromLine = highestN + 1
		}
		if err := h.publisher.Publish(r.Context(), p.listenTopic, cmd); err != nil {
			h.logger.Warn("sse: publish log.listen", "executionId", p.executionID, "err", err)
		}
	}
	listen()

	keepalive := time.NewTicker(h.keepalive)
	defer keepalive.Stop()
	live := false

	// forward writes one coalesced batch, dropping lines that overlap the
	// replay page the client already has. False means the client is gone.
	forward := func(ev msg.ExecutionLogEvent) bool {
		lines := make([]sseLine, 0, len(ev.Lines))
		for _, l := range ev.Lines {
			if l.N <= highestN {
				continue // overlap with the replay page; client has it
			}
			highestN = l.N
			lines = append(lines, sseLine{
				N:         l.N,
				Ts:        l.Ts,
				Stream:    l.Stream,
				Text:      l.Text,
				Continued: l.Continued,
			})
		}
		if len(lines) == 0 {
			return true
		}
		// First live line: announce `live` before the log frame so the
		// dashboard swaps "waiting for runner" for the streaming view.
		if !live {
			live = true
			if !writeStatus(w, flusher, p.executionID, statusLive, "") {
				return false
			}
		}
		return writeFrame(w, flusher, sseFrame{ExecutionID: p.executionID, Lines: lines})
	}

