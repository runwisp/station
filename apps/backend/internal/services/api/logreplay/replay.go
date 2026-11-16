// Package logreplay performs one-shot historical log page fetches: it
// publishes a cmd.log.request for the daemon (routed via Hub) and waits for
// the request-scoped reply (Hub reads the page with a log:subscribe that
// doesn't follow). Shared by the SSE live-tail
// handler (initial tail page) and the REST log-range endpoint (scroll-up).
package logreplay

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/msg"
	"github.com/runwisp/station-backend/internal/platform/log"
	"github.com/runwisp/station-backend/internal/platform/wire"
)

// replayTimeout caps the wait for the daemon's page. The daemon
// reads a bounded line window from its local index so this should resolve
// well under a second in normal operation.
const replayTimeout = 5 * time.Second

// ErrNoReply is returned when the daemon does not answer within the timeout:
// typically because the runner is offline. Handlers map it to 504.
var ErrNoReply = errors.New("logreplay: no reply from runner")

// ErrRefused is returned when the daemon answered that it couldn't serve the
// request (the log is gone, or the request was invalid). Handlers map it to 502.
var ErrRefused = errors.New("logreplay: the runner refused")

// Input identifies the execution and the requested line window. FromLine
// negative means "tail" (e.g. -1000 = last 1000 lines).
type Input struct {
	OrgID       string
	RunnerID    string
	ExecutionID string
	FromLine    int64
	Limit       int64
}

// Page is the daemon's reply: one bounded page of absolutely-numbered
// lines. Final is only true when the page reaches the end of the log AND
// the run is terminal: a running execution always reports Final=false.
type Page struct {
	Lines []msg.LogLine
	Final bool
}

// Service performs the request/reply round-trip.
type Service struct {
	publisher core.EventPublisher
	bus       core.Subscriber
	live      core.LiveConnectionLister
	runs      core.RunDaemonReader
	logger    *slog.Logger
	timeout   time.Duration
	newID     func() string
}

// Deps groups Service constructor arguments.
type Deps struct {
	Publisher core.EventPublisher
	Bus       core.Subscriber
	// Live (optional) fails a request for an offline runner fast with
	// core.ErrRunnerOffline instead of waiting out the reply timeout.
	Live core.LiveConnectionLister
	// Runs (optional) names the daemon that ran the execution, so the request
	// reaches the one holding its log and fails fast with
	// core.ErrRunDaemonOffline while that daemon is away.
	Runs   core.RunDaemonReader
	Logger *slog.Logger
}

// New builds a replay Service.
func New(d Deps) *Service {
	logger := d.Logger
	if logger == nil {
		logger = slog.Default()
	}
	return &Service{
		publisher: d.Publisher,
		bus:       d.Bus,
		live:      d.Live,
		runs:      d.Runs,
		logger:    logger,
		timeout:   replayTimeout,
		newID:     log.NewRequestID,
	}
}

// Replay publishes a cmd.log.request and waits for the single
// page the daemon answers with on the request-scoped topic.
// Errors when no reply arrives within the timeout: callers decide whether
// that's fatal (REST) or best-effort (SSE keeps the live tail going).
func (s *Service) Replay(ctx context.Context, in Input) (Page, error) {
	if in.OrgID == "" || in.RunnerID == "" || in.ExecutionID == "" {
		return Page{}, fmt.Errorf("logreplay: missing required field")
	}
	connID, fingerprint, err := core.RequireRunDaemon(ctx, s.live, s.runs, in.OrgID, in.RunnerID, in.ExecutionID)
	if err != nil {
		return Page{}, err
	}
	requestID := s.newID()

	// Subscribe BEFORE publishing the request so we never miss the reply.
	subCtx, cancelSub := context.WithCancel(ctx)
	defer cancelSub()

	var (
		mu      sync.Mutex
		page    Page
		refusal string
	)
	done := make(chan struct{})
	var doneOnce sync.Once

	err = s.bus.Subscribe(subCtx, msg.TopicExecutionLogResponse(requestID), "", func(m core.InboundMessage) {
		var ev msg.LogReplayChunkEvent
		if derr := wire.Decode(m.Data, &ev); derr != nil {
			s.logger.Warn("logreplay: bad chunk", "requestId", requestID, "err", derr)
			return
		}
		mu.Lock()
		page, refusal = Page{Lines: ev.Lines, Final: ev.Final}, ev.Error
		mu.Unlock()
		doneOnce.Do(func() { close(done) })
	})
	if err != nil {
		return Page{}, fmt.Errorf("logreplay: subscribe: %w", err)
	}

	if perr := s.publisher.Publish(ctx, msg.TopicLogRequest(in.OrgID, in.RunnerID), msg.LogReplayCmd{
		OrgID:       in.OrgID,
		RunnerID:    in.RunnerID,
		ExecutionID: in.ExecutionID,
		RequestID:   requestID,
		FromLine:    in.FromLine,
		Limit:       in.Limit,
		Daemon:      msg.RunDaemon{ConnectionID: connID, Fingerprint: fingerprint},
	}); perr != nil {
		return Page{}, fmt.Errorf("logreplay: publish: %w", perr)
	}

	timer := time.NewTimer(s.timeout)
	defer timer.Stop()
	select {
	case <-done:
	case <-timer.C:
		return Page{}, fmt.Errorf("%w within %s", ErrNoReply, s.timeout)
	case <-ctx.Done():
		return Page{}, ctx.Err()
	}

	mu.Lock()
	defer mu.Unlock()
	if refusal != "" {
		return Page{}, fmt.Errorf("%w: %s", ErrRefused, refusal)
	}
	return page, nil
}
