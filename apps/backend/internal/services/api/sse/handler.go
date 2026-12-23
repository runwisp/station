package sse

import (
	"cmp"
	"context"
	"errors"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/oklog/ulid/v2"

	"github.com/runwisp/station-backend/internal/auth/middleware"
	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/msg"
	"github.com/runwisp/station-backend/internal/platform/timex"
	"github.com/runwisp/station-backend/internal/services/api/logreplay"
)

// keepaliveInterval paces the empty-lines heartbeat frame (and the
// cmd.log.listen lease re-assert riding on it). Load-bearing: some reverse
// proxies close a stream that stays silent for 30s, and most others
// default to 60s, so it must stay well under 30s.
const keepaliveInterval = 20 * time.Second

// SSE status-frame states. Emitted as named `event: status` frames alongside
// the unchanged log `data:` frames so the dashboard always knows what the
// stream is doing, never a silent 200 with 0 bytes. Kept in
// sync with the dash log-streaming client's onStatus handler.
const (
	statusReplayStarted    = "replay-started"
	statusReplayTimeout    = "replay-timeout"
	statusReplayError      = "replay-error"
	statusWaitingForDaemon = "waiting-for-daemon"
	statusViewerAttached   = "viewer-attached"
	statusLive             = "live"
	statusHeartbeat        = "heartbeat"
	statusTerminal         = "terminal"
)

// terminalTailSettle is how long the stream keeps forwarding log lines after
// the terminal update before closing (see streamLive's finish).
const terminalTailSettle = 250 * time.Millisecond

// defaultTailLines is the tail window replayed when the client doesn't pass
// fromLine. Matches the dash's initial request.
const defaultTailLines = 1000

// replayLimit caps the line count of the initial replay page.
const replayLimit = 1000

// permissionLogsRead gates the SSE endpoint. The default roles all hold
// some flavor of `*.read`; standalone users need this exact permission.
const permissionLogsRead = "logs.read"

// Subscriber is the slice of Broker the handler depends on. Pulling it out
// keeps tests off the live messaging layer.
type Subscriber interface {
	Subscribe(executionID string) (<-chan msg.ExecutionLogEvent, func())
}

// Replayer is the slice of logreplay.Service the handler depends on.
type Replayer interface {
	Replay(ctx context.Context, in logreplay.Input) (logreplay.Page, error)
}

// StatusReader resolves an execution's current status: the already-terminal
// guard that stops a raced viewer from subscribing a daemon stream that will
// never produce lines.
type StatusReader interface {
	ExecutionStatus(ctx context.Context, orgID, runnerID, executionID string) (domain.ExecutionStatus, error)
}

// Handler serves the SSE live-tail endpoint.
type Handler struct {
	broker    Subscriber
	publisher core.EventPublisher
	replay    Replayer
	updates   core.Subscriber // execution:update subscription for terminal detection
	status    StatusReader
	execTasks middleware.ExecutionTasks // nil: task-scoped log grants don't apply
	runs      core.RunDaemonReader
	logger    *slog.Logger
	clock     timex.Clock
	keepalive time.Duration // overridable for tests
}

// HandlerDeps groups Handler constructor arguments.
type HandlerDeps struct {
	Broker    Subscriber
	Publisher core.EventPublisher
	Replay    Replayer
	Updates   core.Subscriber
	Status    StatusReader
	ExecTasks middleware.ExecutionTasks
	// Runs (optional) names the daemon that ran the execution, so the live
	// subscription reaches the daemon running it (see msg.RunDaemon).
	Runs   core.RunDaemonReader
	Logger *slog.Logger
}

// NewHandler builds a Handler.
func NewHandler(d HandlerDeps) *Handler {
	logger := cmp.Or(d.Logger, slog.Default())
	return &Handler{
		broker:    d.Broker,
		publisher: d.Publisher,
		replay:    d.Replay,
		updates:   d.Updates,
		status:    d.Status,
		execTasks: d.ExecTasks,
		runs:      d.Runs,
		logger:    logger,
		clock:     timex.System(),
		keepalive: keepaliveInterval,
	}
}

// authorizeSSE replicates the huma Permissions middleware for a chi-only SSE
// route: session present and scoped to orgID (the router's
// middleware.OrgScope narrows it for any org the user belongs to), permission
// held globally or through the same resource- and runner-scoped grants the
// REST routes accept (tasks resolves a {taskId}'s runner, runs a run's task;
// nil skips that). On
// any failure it writes the JSON error and returns ok=false.
func authorizeSSE(w http.ResponseWriter, r *http.Request, orgID, permission string, tasks middleware.TaskRunners, runs middleware.ExecutionTasks) (core.Session, bool) {
	sess, ok := middleware.SessionFromContext(r.Context())
	if !ok {
		writeJSONError(w, http.StatusUnauthorized, "not signed in")
		return sess, false
	}
	if sess.ActiveOrgID == "" || sess.ActiveOrgID != orgID {
		writeJSONError(w, http.StatusForbidden, "not a member of this organization")
		return sess, false
	}
	param := func(name string) string { return chi.URLParam(r, name) }
	if !middleware.Permitted(r.Context(), tasks, runs, sess, permission, param) {
		writeJSONError(w, http.StatusForbidden, "missing permission: "+permission)
		return sess, false
	}
	return sess, true
}

// prepSSEStream checks the ResponseWriter can flush, clears the server
// WriteTimeout (SSE streams stay open for hours), writes the SSE response headers, and flushes them.
// Returns ok=false (after writing a JSON error) when streaming is unsupported.
func prepSSEStream(w http.ResponseWriter, logger *slog.Logger) (http.Flusher, bool) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeJSONError(w, http.StatusInternalServerError, "streaming unsupported")
		return nil, false
	}
	if err := http.NewResponseController(w).SetWriteDeadline(time.Time{}); err != nil {
		logger.Warn("sse: clearing write deadline failed, stream may be cut by WriteTimeout", "err", err)
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	flusher.Flush()
	return flusher, true
}

// streamParams carries the request-scoped identifiers shared by the replay
// and live-tail stages of ServeHTTP.
type streamParams struct {
	orgID       string
	runnerID    string
	executionID string
	fromLine    int64
	listenCmd   msg.LogListenCmd
	listenTopic string
}

// ServeHTTP is the chi-mounted handler at
// GET /api/v1/orgs/{orgId}/runners/{runnerId}/runs/{runId}/logs/stream.
func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	orgID := chi.URLParam(r, "orgId")
	runnerID := chi.URLParam(r, "runnerId")
	executionID := chi.URLParam(r, "runId")
	if orgID == "" || runnerID == "" || executionID == "" {
		writeJSONError(w, http.StatusBadRequest, "missing path parameter")
		return
	}

	if _, ok := authorizeSSE(w, r, orgID, permissionLogsRead, nil, h.execTasks); !ok {
		return
	}

	fromLine, err := parseFromLine(r)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}

	// The path's org is the one the caller holds logs.read in; the execution
	// must be that org's, or this would stream another org's log, and the
	// path's runner's, or the hub would ask another runner's daemon for it.
	if h.status != nil {
		_, serr := h.status.ExecutionStatus(r.Context(), orgID, runnerID, executionID)
		switch {
		case errors.Is(serr, core.ErrNotFound):
			writeJSONError(w, http.StatusNotFound, "run not found")
			return
		case serr != nil:
			// Fail closed: without the lookup nothing ties the run to this runner.
			h.logger.Error("sse: run lookup", "err", serr)
			writeJSONError(w, http.StatusServiceUnavailable, "run lookup failed")
			return
		}
	}

	flusher, ok := prepSSEStream(w, h.logger)
	if !ok {
		return
	}

	// Register with the live broker BEFORE asking Hub to start streaming so
	// no line falls between the cracks.
	viewerCh, unsubscribe := h.broker.Subscribe(LogStreamKey(orgID, executionID))
	defer unsubscribe()

	// The live log:line stream carries no terminal marker: completion is
	// signalled by the execution:update event. Subscribe before the status
	// guard so a terminal transition can never slip between the two.
	terminalCh, cancelUpdates := h.subscribeTerminal(r.Context(), orgID, executionID)
	defer cancelUpdates()

	// Already-terminal guard: a viewer racing the run's end would otherwise
	// hang on a daemon stream that will never produce lines. Best-effort:
	// on lookup errors we proceed and rely on the replay page + updates.
	if h.status != nil {
		if st, serr := h.status.ExecutionStatus(r.Context(), orgID, runnerID, executionID); serr == nil && st.IsTerminal() {
			h.writeStatus(w, flusher, executionID, statusTerminal, string(st))
			writeFrame(w, flusher, sseFrame{ExecutionID: executionID, Final: true})
			return
		}
	}

	// One ULID per SSE stream identifies this viewer to Hub's per-execution
	// viewer set. Two browser tabs on the same execution are two viewers, so
	// one closing never cuts the other's stream.
	viewerID := ulid.Make().String()

	// The listen that tells Hub to begin streaming (or, if another viewer
	// already is, just registers this viewer) goes out once the replay page
	// is written, from the line after it (streamLive). Listen is
	// level-triggered: it is re-published on every keepalive tick so the
	// daemon stream is re-asserted after the daemon reconnects. Pair with the
	// matching stop on every exit path.
	listenCmd := msg.LogListenCmd{
		OrgID:       orgID,
		RunnerID:    runnerID,
		ExecutionID: executionID,
		ViewerID:    viewerID,
	}
	if h.runs != nil {
		if connID, fp, rerr := h.runs.RunDaemon(r.Context(), orgID, executionID); rerr == nil {
			listenCmd.Daemon = msg.RunDaemon{ConnectionID: connID, Fingerprint: fp}
		}
	}
	listenTopic := msg.TopicLogListen(orgID, runnerID)
	stopTopic := msg.TopicLogStop(orgID, runnerID)
	// The viewer is now attached to the live broker: tell the dashboard so it
	// can drop the "connecting…" banner even before the first line arrives.
	h.writeStatus(w, flusher, executionID, statusViewerAttached, "")
	// publishStop is idempotent so the terminal-frame path can publish
	// synchronously (so callers observe the stop before the response body
	// closes) while the defer still covers client-disconnect / channel-close
	// exit paths.
	var stopOnce sync.Once
	publishStop := func() {
		stopOnce.Do(func() {
			// Use a fresh context: r.Context() may already be cancelled.
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			if err := h.publisher.Publish(ctx, stopTopic, msg.LogStopCmd{
				OrgID:       orgID,
				RunnerID:    runnerID,
				ExecutionID: executionID,
				ViewerID:    viewerID,
			}); err != nil {
				h.logger.Warn("sse: publish log.stop", "executionId", executionID, "err", err)
			}
		})
	}
	defer publishStop()

	p := streamParams{
		orgID:       orgID,
		runnerID:    runnerID,
		executionID: executionID,
		fromLine:    fromLine,
		listenCmd:   listenCmd,
		listenTopic: listenTopic,
	}

	highestN, replayFailed, done := h.runReplay(r, w, flusher, p, publishStop)
	if done {
		return
	}

	h.streamLive(r, w, flusher, p, viewerCh, terminalCh, highestN, replayFailed, publishStop)
}
