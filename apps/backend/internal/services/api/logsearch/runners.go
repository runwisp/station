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
	tasks   grepTasks              // both empty for every task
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
		tasks, scoped := keys[id]
		if len(rs.req.Runners) > 0 && !slices.Contains(rs.req.Runners, id) || keys != nil && !scoped {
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
		g := &runnerGrep{tasks: tasks, daemons: map[string]*daemonGrep{}}
		for _, c := range conns {
			g.daemons[c.ID] = &daemonGrep{}
		}
		g.pending = len(g.daemons)
		rs.runners[id] = g
		rs.pending++
	}
	return nil
}

// grepTasks are the tasks one runner's daemon searches, as it knows their
// runs: by the station's id (inline dispatches, declared services) and, for a
// synced task, by its runwisp.toml name too (config dispatches, its service).
type grepTasks struct{ ids, names []string }

// taskKeys maps each runner to its grepTasks and sets allowed; both nil when
// every task is searched.
func (rs *runnerSearch) taskKeys(ctx context.Context) (map[string]grepTasks, error) {
	if len(rs.req.Tasks) == 0 {
		return nil, nil
	}
	rs.allowed = make(map[string]bool, len(rs.req.Tasks))
	for _, id := range rs.req.Tasks {
		rs.allowed[id] = true
	}
	tasks, err := rs.s.store.Tasks(ctx, rs.req.OrgID, rs.req.Tasks)
	if err != nil {
		return nil, err
	}
	keys := make(map[string]grepTasks, len(tasks))
	for _, t := range tasks {
		g := keys[t.RunnerID]
		g.ids = append(g.ids, t.ID)
		if t.Sync != nil {
			g.names = append(g.names, t.Name)
		}
		keys[t.RunnerID] = g
	}
	return keys, nil
}

// publish reports each runner searching and sends a grep to each of its
// daemons. A grep that can't be published counts as failed.
func (rs *runnerSearch) publish(ctx context.Context) {
	for _, id := range slices.Sorted(maps.Keys(rs.runners)) {
		g := rs.runners[id]
		rs.m.Source(rs.event(id, StateSearching))
		for connID := range g.daemons {
			err := rs.s.publisher.Publish(ctx, msg.TopicLogGrep(rs.req.OrgID, id), msg.LogGrepCmd{
				RequestID:     rs.requestID,
				OrgID:         rs.req.OrgID,
				RunnerID:      id,
				ConnectionID:  connID,
				Terms:         rs.req.Query.Terms(),
				CaseSensitive: rs.req.CaseSensitive,
				TaskIDs:       g.tasks.ids,
				TaskNames:     g.tasks.names,
				Since:         rs.req.Since,
				Until:         rs.req.Until,
				Context:       HitContext,
				MaxHits:       DefaultMaxHits,
				MaxBytes:      maxGrepBytes,
				Timeout:       grepTimeout,
			})
			if err != nil {
				rs.handle(ctx, msg.LogGrepEvent{RunnerID: id, ConnectionID: connID, Done: true, Err: "the search could not be sent"})
			}
		}
	}
}

// handle applies one daemon's event: its hits, its progress, and its end.
func (rs *runnerSearch) handle(ctx context.Context, ev msg.LogGrepEvent) {
	g := rs.runners[ev.RunnerID]
	if g == nil || g.pending == 0 {
		return
	}
	d := g.daemons[ev.ConnectionID]
	if d == nil || d.done {
		return
	}
	rs.admit(ctx, ev)
	d.progress = ev.Progress
	state := StateSearching
	if ev.Done {
		d.done = true
		g.pending--
		switch ev.Stopped {
		case "timeout":
			g.state = cmp.Or(g.state, StateTimeout)
			rs.truncated = true
		case "maxHits", "maxBytes":
			rs.truncated = true
		}
		if ev.Err != "" {
			g.state, g.reason = StateError, ev.Err
		}
		if g.pending == 0 {
			rs.pending--
			state = cmp.Or(g.state, StateDone)
		}
	}
	rs.m.Source(rs.event(ev.RunnerID, state))
}

// admit checks a frame's hits against their runs' rows with one read and
// hands the merger those of a live run of this runner and of a task the
// caller may read. The daemon is not trusted to have filtered them.
func (rs *runnerSearch) admit(ctx context.Context, ev msg.LogGrepEvent) {
	if len(ev.Hits) == 0 {
		return
	}
	seen := map[string]bool{}
	ids := make([]string, 0, len(ev.Hits))
	for _, h := range ev.Hits {
		if !seen[h.ExecutionID] {
			seen[h.ExecutionID] = true
			ids = append(ids, h.ExecutionID)
		}
	}
	runs, err := rs.s.store.RunTasks(ctx, rs.req.OrgID, ids)
	if err != nil {
		if ctx.Err() == nil {
			rs.s.logger.Warn("logsearch: resolve hits", "requestId", rs.requestID, "err", err)
		}
		return
	}
	hits := make([]Hit, 0, len(ev.Hits))
	for _, h := range ev.Hits {
		run, ok := runs[h.ExecutionID]
		if !ok || run.RunnerID != ev.RunnerID || rs.allowed != nil && !rs.allowed[run.TaskID] {
			continue
		}
		hits = append(hits, Hit{
			RunID: h.ExecutionID, TaskID: run.TaskID, TaskName: run.TaskName, RunnerID: run.RunnerID,
			TaskCounter: run.TaskCounter, StartedAt: run.StartedAt,
			Line: h.Line, Before: h.Before, After: h.After,
		})
	}
	rs.m.Hits(SourceRunner, ev.RunnerID, hits)
}

// end gives up on the runners still searching: each gets a cancel and
// state as its final one.
func (rs *runnerSearch) end(ctx context.Context, state string) {
	ctx = context.WithoutCancel(ctx) // ctx may be what ended
	for _, id := range slices.Sorted(maps.Keys(rs.runners)) {
		g := rs.runners[id]
		if g.pending == 0 {
			continue
		}
		g.pending = 0
		if err := rs.s.publisher.Publish(ctx, msg.TopicLogGrep(rs.req.OrgID, id), msg.LogGrepCancel{
			RequestID: rs.requestID, OrgID: rs.req.OrgID, RunnerID: id, Cancel: true,
		}); err != nil {
			rs.s.logger.Warn("logsearch: cancel grep", "requestId", rs.requestID, "runnerId", id, "err", err)
		}
		rs.m.Source(rs.event(id, state))
	}
	rs.pending = 0
}

// event is the runner's source state, its daemons' progress summed.
func (rs *runnerSearch) event(id, state string) SourceEvent {
	g := rs.runners[id]
	ev := SourceEvent{Source: SourceRunner, RunnerID: id, Name: id, State: state}
	if state == StateError {
		ev.Reason = g.reason
	}
	for _, d := range g.daemons {
		ev.Progress.RunsScanned += d.progress.RunsScanned
		ev.Progress.RunsTotal += d.progress.RunsTotal
		ev.Progress.BytesScanned += d.progress.BytesScanned
	}
	return ev
}
