package logsearch

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"slices"
	"time"

	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/logquery"
	"github.com/runwisp/station-backend/internal/msg"
	"github.com/runwisp/station-backend/internal/platform/wire"
)

// Limits of one search of the runners' logs.
const (
	// orgSearchTimeout bounds the whole search. A daemon gets a little less, so
	// that its own timeout ends its grep with a result before this gives up.
	orgSearchTimeout = 30 * time.Second
	grepTimeout      = orgSearchTimeout - 2*time.Second
	// maxGrepBytes caps the hit text one daemon sends for one search.
	maxGrepBytes = 1 << 20
	// HitContext is how many lines before and after a hit come with it.
	HitContext = 2
)

// Request is one org-wide search.
type Request struct {
	OrgID string
	// Query is the compiled query; Text is as typed.
	Query         logquery.Query
	Text          string
	CaseSensitive bool
	// Tasks limits the search to these tasks, empty for every task. A hit of
	// any other task is dropped, so a caller who may read only some tasks'
	// logs passes those.
	Tasks []string
	// Runners limits the search to these runners, empty for every runner.
	Runners []string
	// Since and Until, unix ms, keep the runs that overlap [Since, Until];
	// 0 for no bound.
	Since, Until int64
	// After, set for a later page, resumes the stored-log search there;
	// the runners were searched in full on the first page.
	After *IndexCursor
}

// SearchRunners greps the local logs of the org's runners and feeds m: a
// source state for every runner in scope (offline and old ones as not
// searched), updated as its daemons report progress, and the hits, each
// checked against its run's row first. It returns once every runner is done,
// the search timed out, or ctx ended (the caller left, or m's cap was
// reached); whatever is still searching then gets a cancel. truncated is
// true when there may be more hits than were found. It is a Source.
func (s *Service) SearchRunners(ctx context.Context, req Request, m *Merger) (truncated bool) {
	if req.After != nil {
		return false
	}
	rs := &runnerSearch{s: s, req: req, m: m, requestID: s.newID(), runners: map[string]*runnerGrep{}}
	if err := rs.plan(ctx); err != nil {
		rs.fail(err)
		return false
	}
	if rs.pending == 0 {
		return false
	}

	// Subscribe before publishing, so no event is missed.
	subCtx, stop := context.WithCancel(ctx)
	defer stop()
	events := make(chan msg.LogGrepEvent, 64)
	if err := s.bus.Subscribe(subCtx, msg.TopicLogGrepEvents(rs.requestID), "", func(in core.InboundMessage) {
		var ev msg.LogGrepEvent
		if err := wire.Decode(in.Data, &ev); err != nil {
			s.logger.Warn("logsearch: bad grep event", "requestId", rs.requestID, "err", err)
			return
		}
		select {
		case events <- ev:
		case <-subCtx.Done():
		}
	}); err != nil {
		rs.fail(fmt.Errorf("subscribe: %w", err))
		return false
	}
	timer := s.clock.NewTimer(orgSearchTimeout)
	defer timer.Stop()
	rs.publish(ctx)

	for rs.pending > 0 {
		select {
		case ev := <-events:
			rs.handle(ctx, ev)
		case <-timer.C():
			rs.end(ctx, StateTimeout)
			return true
		case <-ctx.Done():
			rs.end(ctx, StateDone)
			return true
		}
	}
	return rs.truncated
}

// fail reports a search that could not start as one runner source error.
func (rs *runnerSearch) fail(err error) {
	rs.s.logger.Warn("logsearch: search runners", "orgId", rs.req.OrgID, "err", err)
	rs.m.Source(SourceEvent{Source: SourceRunner, State: StateError, Reason: "the runners could not be searched"})
}

// runnerSearch is the state of one SearchRunners call. It is only touched
// from that call's goroutine.
type runnerSearch struct {
	s         *Service
	req       Request
	m         *Merger
	requestID string
	allowed   map[string]bool // nil: every task
	runners   map[string]*runnerGrep
	pending   int // runners still searching
	truncated bool
}

// runnerGrep is one runner's part of the search: a grep on each of its
// daemons, as each holds its own runs' logs.
type runnerGrep struct {
	tasks   []string               // daemon-side task keys, nil for every task
	daemons map[string]*daemonGrep // by connection ID
	pending int                    // daemons still searching
	state   string                 // the final state when not done
	reason  string
}

type daemonGrep struct {
	progress msg.LogGrepProgress
	done     bool
}

// plan picks the runners to search and reports the ones it can't.
func (rs *runnerSearch) plan(ctx context.Context) error {
	org := rs.req.OrgID
	ids, err := rs.s.store.RunnerIDs(ctx, org)
	if err != nil {
		return fmt.Errorf("logsearch: runners: %w", err)
	}
	keys, err := rs.taskKeys(ctx)
	if err != nil {
		return fmt.Errorf("logsearch: tasks: %w", err)
	}
	online, err := rs.s.fleet.OnlineRunners(ctx, org)
	if err != nil {
		return fmt.Errorf("logsearch: online runners: %w", err)
	}
	for _, id := range ids {
		if len(rs.req.Runners) > 0 && !slices.Contains(rs.req.Runners, id) || keys != nil && len(keys[id]) == 0 {
			continue // out of scope
		}
		var conns []domain.RunnerConnection
		if slices.Contains(online, id) {
			if conns, err = rs.s.live.ListForOrg(ctx, org, id); err != nil {
				return fmt.Errorf("logsearch: connections: %w", err)
			}
		}
		if len(conns) == 0 {
			rs.m.Source(SourceEvent{Source: SourceRunner, RunnerID: id, Name: id, State: StateNotSearched, Reason: ReasonOffline})
			continue
		}
		g := &runnerGrep{tasks: keys[id], daemons: map[string]*daemonGrep{}}
		for _, c := range conns {
			g.daemons[c.ID] = &daemonGrep{}
		}
		g.pending = len(g.daemons)
		rs.runners[id] = g
		rs.pending++
	}
	return nil
}

