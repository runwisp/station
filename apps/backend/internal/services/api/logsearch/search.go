// Package logsearch performs one-shot per-execution log full-text searches: it
// publishes a cmd.log.search for the daemon (routed via Hub) and waits for the
// request-scoped reply (Hub sends log:search). The daemon greps that execution's
// on-disk (live/recent) log; archived/rotated lines are not searchable here.
// The per-task aggregation across executions lives in the REST handler.
//
// It also runs the org-wide search's sources, fed into one capped,
// deduplicated stream by a Merger (merge.go): the runners (runners.go), a
// log:search fan-out over every connected daemon, and the stored-log index
// (indexed.go).
package logsearch

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/logindex"
	"github.com/runwisp/station-backend/internal/msg"
	"github.com/runwisp/station-backend/internal/platform/log"
	"github.com/runwisp/station-backend/internal/platform/timex"
	"github.com/runwisp/station-backend/internal/platform/wire"
)

// searchTimeout caps the wait for the daemon's search result. A search greps a
// bounded on-disk window, so this resolves well under a second in normal
// operation; the ceiling mostly guards against an offline/too-old runner.
const searchTimeout = 5 * time.Second

// ErrNoReply is returned when the daemon does not answer within the timeout:
// typically the runner is offline.
// Handlers map it to 504.
var ErrNoReply = errors.New("logsearch: no reply from runner")

// ErrRefused is returned when the daemon answered that it couldn't serve the
// request (the log is gone, or the request was invalid). Handlers map it to 502.
var ErrRefused = errors.New("logsearch: the runner refused")

// Input identifies the execution and the query. FromLine resumes a paginated
// scan (skip lines with absolute number <= FromLine).
type Input struct {
	OrgID         string
	RunnerID      string
	ExecutionID   string
	Query         string
	Regex         bool
	CaseSensitive bool
	Limit         int64
	FromLine      int64
}

// Result is the daemon's reply for one execution: matching lines ordered by
// ascending line number, plus the pagination cursor. Exhausted is true when the
// whole on-disk log was scanned; otherwise NextLine is the resume cursor.
type Result struct {
	Hits      []msg.LogLine
	NextLine  int64
	Exhausted bool
}

// Service performs the request/reply round-trip, and the org-wide search of
// the runners' logs (runners.go).
type Service struct {
	publisher core.EventPublisher
	bus       core.Subscriber
	live      core.LiveConnectionLister
	runs      core.RunDaemonReader
	fleet     core.FleetReader
	store     Store
	gate      core.LogIndexGate
	blobs     Blobs
	index     logindex.Index
	slot      func(ctx context.Context, orgID string) (release func(), err error)
	clock     timex.Clock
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
	Runs core.RunDaemonReader
	// Fleet and Store back SearchRunners, which also needs Live.
	Fleet core.FleetReader
	Store Store
	// Gate, Blobs and Index back SearchIndex, with Store. A nil Gate allows
	// every org.
	Gate  core.LogIndexGate
	Blobs Blobs
	Index logindex.Index
	// Slot (optional) waits for one of the org's stored-log scan slots,
	// shared with the single-run stored-log search
	// (dispatchmgmt.Service.SearchSlot); release gives it back.
	Slot   func(ctx context.Context, orgID string) (release func(), err error)
	Clock  timex.Clock
	Logger *slog.Logger
}

// New builds a search Service.
func New(d Deps) *Service {
	logger := d.Logger
	if logger == nil {
		logger = slog.Default()
	}
	clock := d.Clock
	if clock == nil {
		clock = timex.System()
	}
	return &Service{
		publisher: d.Publisher,
		bus:       d.Bus,
		live:      d.Live,
		runs:      d.Runs,
		fleet:     d.Fleet,
		store:     d.Store,
		gate:      d.Gate,
		blobs:     d.Blobs,
		index:     d.Index,
		slot:      d.Slot,
		clock:     clock,
		logger:    logger,
		timeout:   searchTimeout,
		newID:     log.NewRequestID,
	}
}

// Search publishes a cmd.log.search and waits for the single result
// the daemon answers with on the request-scoped topic. ErrNoReply when no
// reply arrives within the timeout (runner offline or too old).
func (s *Service) Search(ctx context.Context, in Input) (Result, error) {
	if in.OrgID == "" || in.RunnerID == "" || in.ExecutionID == "" {
		return Result{}, fmt.Errorf("logsearch: missing required field")
	}
	connID, fingerprint, err := core.RequireRunDaemon(ctx, s.live, s.runs, in.OrgID, in.RunnerID, in.ExecutionID)
	if err != nil {
		return Result{}, err
	}
	if in.Query == "" {
		return Result{}, fmt.Errorf("logsearch: empty query")
	}
	requestID := s.newID()

	// Subscribe BEFORE publishing so we never miss the reply.
	subCtx, cancelSub := context.WithCancel(ctx)
	defer cancelSub()

	var (
		mu      sync.Mutex
		result  Result
		refusal string
	)
	done := make(chan struct{})
	var doneOnce sync.Once

	err = s.bus.Subscribe(subCtx, msg.TopicExecutionLogSearchResponse(requestID), "", func(m core.InboundMessage) {
		var ev msg.LogSearchChunkEvent
		if derr := wire.Decode(m.Data, &ev); derr != nil {
			s.logger.Warn("logsearch: bad chunk", "requestId", requestID, "err", derr)
			return
		}
		mu.Lock()
		result, refusal = Result{Hits: ev.Hits, NextLine: ev.NextLine, Exhausted: ev.Exhausted}, ev.Error
		mu.Unlock()
		doneOnce.Do(func() { close(done) })
	})
	if err != nil {
		return Result{}, fmt.Errorf("logsearch: subscribe: %w", err)
	}

	if perr := s.publisher.Publish(ctx, msg.TopicLogSearch(in.OrgID, in.RunnerID), msg.LogSearchCmd{
		OrgID:         in.OrgID,
		RunnerID:      in.RunnerID,
		ExecutionID:   in.ExecutionID,
		RequestID:     requestID,
		Query:         in.Query,
		Regex:         in.Regex,
		CaseSensitive: in.CaseSensitive,
		Limit:         in.Limit,
		FromLine:      in.FromLine,
		Daemon:        msg.RunDaemon{ConnectionID: connID, Fingerprint: fingerprint},
	}); perr != nil {
		return Result{}, fmt.Errorf("logsearch: publish: %w", perr)
	}

	timer := time.NewTimer(s.timeout)
	defer timer.Stop()
	select {
	case <-done:
	case <-timer.C:
		return Result{}, fmt.Errorf("%w within %s", ErrNoReply, s.timeout)
	case <-ctx.Done():
		return Result{}, ctx.Err()
	}

	mu.Lock()
	defer mu.Unlock()
	if refusal != "" {
		return Result{}, fmt.Errorf("%w: %s", ErrRefused, refusal)
	}
	return result, nil
}
