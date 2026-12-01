package taskmgmt

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/msg"
	"github.com/runwisp/station-backend/internal/platform/pgdb"
	"github.com/runwisp/station-backend/internal/platform/wire"
)

// maxConcurrentSyncs bounds the tasks:sync transactions running at once and
// syncTimeout each one, wait for its turn included (the hub stops waiting
// after relayTimeout, also 15s, and the daemon asks again). The hub gives up
// on a reply without cancelling the handler, so without them a daemon
// re-sending a 10,000-task sync every few seconds stacks up serializable
// transactions until the org pool, shared by every org, is gone.
// An org runs one sync at a time, so one org's flood can't hold every slot
// and keep the other orgs' daemons waiting.
const (
	maxConcurrentSyncs = 4
	syncTimeout        = 15 * time.Second
)

// syncGate queues syncs for their org's turn and then a station-wide slot,
// so a runner fleet of one org connecting at once is synced one by one
// instead of all but one being refused.
type syncGate struct {
	slots chan struct{}
	mu    sync.Mutex
	orgs  map[string]*orgTurn
}

// orgTurn is one org's single sync slot and the syncs holding or awaiting it.
type orgTurn struct {
	slot chan struct{}
	refs int
}

func newSyncGate(n int) *syncGate {
	return &syncGate{slots: make(chan struct{}, n), orgs: map[string]*orgTurn{}}
}

// enter waits until org's sync may run, or ctx ends. leave must be called
// once the sync is done.
func (g *syncGate) enter(ctx context.Context, org string) (leave func(), err error) {
	g.mu.Lock()
	t := g.orgs[org]
	if t == nil {
		t = &orgTurn{slot: make(chan struct{}, 1)}
		g.orgs[org] = t
	}
	t.refs++
	g.mu.Unlock()
	drop := func() {
		g.mu.Lock()
		if t.refs--; t.refs == 0 {
			delete(g.orgs, org)
		}
		g.mu.Unlock()
	}
	select {
	case t.slot <- struct{}{}:
	case <-ctx.Done():
		drop()
		return nil, ctx.Err()
	}
	select {
	case g.slots <- struct{}{}:
	case <-ctx.Done():
		<-t.slot
		drop()
		return nil, ctx.Err()
	}
	return func() { <-g.slots; <-t.slot; drop() }, nil
}

// SubscribeRunnerSync answers the hub's req.runner.tasks.sync (a daemon's
// tasks:sync) and req.runner.tasks.hash (whether a hello's catalog hash is
// already known) until ctx is cancelled. A refusal still replies, with Code
// set, so the hub doesn't wait out its timeout.
func (s *Service) SubscribeRunnerSync(ctx context.Context, bus core.Replier, queue string, logger *slog.Logger) error {
	gate := newSyncGate(maxConcurrentSyncs)
	if err := bus.SubscribeReply(ctx, msg.TopicReqRunnerTasksSync, queue, func(m core.InboundMessage) ([]byte, error) {
		var req msg.RunnerTasksSyncRequest
		if err := wire.Decode(m.Data, &req); err != nil {
			return wire.Encode(msg.RunnerTasksSyncReply{Code: "invalid", Error: "malformed request"})
		}
		ctx, cancel := context.WithTimeout(ctx, syncTimeout)
		defer cancel()
		leave, err := gate.enter(ctx, req.OrgID)
		if err != nil {
			// The hub has given up by now; busy is retryable all the same.
			return wire.Encode(msg.RunnerTasksSyncReply{Code: "busy", Error: "too many task syncs waiting; try again shortly"})
		}
		defer leave()
		in := SyncRunnerTasksInput{SyncID: req.Hash, Tasks: make([]SyncTaskInput, len(req.Tasks)), StationServices: req.Services}
		for i, t := range req.Tasks {
			in.Tasks[i] = toSyncTaskInput(t)
		}
		sum, err := s.SyncRunnerTasks(ctx, req.OrgID, req.RunnerID, in)
		if err != nil {
			logger.Info("taskmgmt: tasks sync refused", "orgId", req.OrgID, "runnerId", req.RunnerID, "err", err)
			return wire.Encode(msg.RunnerTasksSyncReply{Code: syncRefusalCode(err), Error: err.Error()})
		}
		return wire.Encode(msg.RunnerTasksSyncReply{
			Added: sum.Added, Updated: sum.Updated, Removed: sum.MarkedOutOfSync, Total: sum.Total,
		})
	}); err != nil {
		return err
	}
	return bus.SubscribeReply(ctx, msg.TopicReqRunnerTasksHash, queue, func(m core.InboundMessage) ([]byte, error) {
		var req msg.RunnerTasksHashRequest
		if err := wire.Decode(m.Data, &req); err != nil {
			return wire.Encode(msg.RunnerTasksHashReply{})
		}
		known, err := s.TasksHashKnown(ctx, req.OrgID, req.RunnerID, req.Hash)
		if err != nil {
			logger.Warn("taskmgmt: tasks hash lookup", "orgId", req.OrgID, "runnerId", req.RunnerID, "err", err)
		}
		return wire.Encode(msg.RunnerTasksHashReply{Known: known})
	})
}

// syncRefusalCode is the protocol error code a refused sync reaches the
// daemon with. A malformed catalog is final (the daemon must not resend it
// unchanged). Only a transient failure is the retryable unavailable: the
// daemon holds its run reports until the sync settles, so retrying one that
// fails every time would stall them for good.
func syncRefusalCode(err error) string {
	switch {
	case errors.Is(err, ErrInvalid):
		return "invalid"
	case errors.Is(err, ErrUnknownRunner):
		return "not_found"
	case pgdb.Transient(err):
		return "unavailable"
	}
	return "internal"
}

// toSyncTaskInput maps one catalog task onto the sync input. The daemon's
// TOML spellings ("on_failure", a "constant" retry backoff) are normalized
// here rather than rejected.
func toSyncTaskInput(t msg.RunnerTask) SyncTaskInput {
	enabled := t.Enabled
	out := SyncTaskInput{
		Name:                t.Name,
		Kind:                domain.TaskKind(t.Kind),
		Group:               t.Group,
		ComposeService:      t.ComposeService,
		Description:         t.Description,
		Enabled:             &enabled,
		Script:              t.Script,
		Timeout:             t.Timeout,
		Env:                 t.Env,
		GracefulStop:        t.GracefulStop,
		LogMaxSize:          t.LogMaxSize,
		LogOnFull:           t.LogOnFull,
		ConcurrencyLimit:    t.MaxConcurrent,
		ConcurrencyBehavior: domain.ConcurrencyBehavior(t.OnOverlap),
		RestartPolicy:       mapRestartPolicy(t.RestartPolicy),
		MaxRetries:          t.MaxRetries,
		ManualTrigger:       t.ManualTrigger,
		RetryDelay:          t.RetryDelay,
		RetryBackoff:        mapRetryBackoff(t.RetryBackoff),
		Jitter:              t.Jitter,
		CatchUp:             domain.MissedRunPolicy(t.CatchUp),
		MaxCatchUpRuns:      t.MaxCatchUpRuns,
		InputDefinition:     toInputDefinition(t.Params),
		Instances:           t.Instances,
		Autostart:           t.Autostart,
		RestartDelay:        t.RestartDelay,
		RestartBackoff:      mapServiceRestartBackoff(t.RestartBackoff),
		BackoffResetAfter:   t.BackoffResetAfter,
	}
	for _, s := range t.Schedules {
		enabled := s.Enabled
		out.Schedules = append(out.Schedules, ScheduleInput{Cron: s.Cron, Timezone: s.Timezone, Enabled: &enabled})
	}
	return out
}

// toInputDefinition maps the catalog's parameters, keyed by name. Each keeps
// its declaration index as Order, so the order survives the map. Unknown
// kind/type strings pass through; validateInputDefinition rejects them.
func toInputDefinition(in []msg.RunnerTaskParam) domain.InputDefinition {
	if len(in) == 0 {
		return nil
	}
	out := make(domain.InputDefinition, len(in))
	for i, p := range in {
		out[p.Key] = domain.TaskParam{
			Kind:        domain.TaskParamKind(p.Kind),
			Type:        domain.TaskParamType(p.Type),
			Required:    p.Required,
			Default:     p.Default,
			Choices:     p.Choices,
			AllowCustom: p.AllowCustom,
			Description: p.Description,
			Order:       i,
		}
	}
	return out
}

func mapRestartPolicy(in string) domain.RestartPolicy {
	switch in {
	case "", "never":
		return domain.RestartNever
	case "always":
		return domain.RestartAlways
	case "on_failure", "on-failure":
		return domain.RestartOnFailure
	}
	return domain.RestartPolicy(in)
}

// mapRetryBackoff: "constant" (or unknown) is unset, which the station
// treats as its default rather than failing the whole sync.
func mapRetryBackoff(in string) *domain.RetryBackoff {
	var v domain.RetryBackoff
	switch in {
	case "linear":
		v = domain.RetryBackoffLinear
	case "exponential":
		v = domain.RetryBackoffExponential
	default:
		return nil
	}
	return &v
}

// mapServiceRestartBackoff: empty or unknown is nil (the daemon default).
func mapServiceRestartBackoff(in string) *domain.ServiceRestartBackoff {
	var v domain.ServiceRestartBackoff
	switch in {
	case "constant":
		v = domain.ServiceRestartConstant
	case "linear":
		v = domain.ServiceRestartLinear
	case "exponential":
		v = domain.ServiceRestartExponential
	default:
		return nil
	}
	return &v
}
