package forwarder

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/msg"
	"github.com/runwisp/station-backend/internal/platform/wire"
	"github.com/runwisp/station-backend/internal/protocol/daemon"
	"github.com/runwisp/station-backend/internal/services/hub/wsserver"
)

// DefaultViewerExpiry is how long a viewer's listen lease survives without a
// refresh. The SSE keepalive fires every 30s, so 90s tolerates three missed
// keepalives before Hub assumes the viewer is gone and ends the daemon's log
// stream.
const DefaultViewerExpiry = 90 * time.Second

// sweepInterval paces the lease-expiry sweep. It need not be tight: a lapsed
// viewer only costs the daemon-side log shipping until the next sweep, and the
// daemon drops lines on a full outbound queue regardless.
const sweepInterval = 30 * time.Second

// execViewers is the per-execution viewer state the hub holds while the
// daemon is connected. orgID/runnerID address the runner; sub is the live
// log:subscribe serving the viewers, nil when none is open (never sent, or
// ended by its result). A daemon reconnect lands a fresh connection without
// subscriptions, so a sub on another connection than the one resolved now is
// replaced even while the viewers' leases are live.
type execViewers struct {
	orgID    string
	runnerID string
	sub      *subscription
	leases   map[string]time.Time // viewerID -> expiresAt
}

// viewerKey names one execution's viewers. Keyed by org as well as execution
// ID, like ownerKey: an ID is unique within an org only, and one org's
// listen must never take over or end another org's subscription.
type viewerKey struct {
	orgID, executionID string
}

// subscription is one following log:subscribe. id is set once the command
// is queued.
type subscription struct {
	connID string
	id     string
	// ended is set when unsubscribe came before the id was known; whoever
	// sets the id then sends the cancel.
	ended bool
}

// SubscribeLogCommands wires the cmd.log.* subscribers. Each decodes the
// payload and hands it to its handler, which resolves the connection of the
// daemon holding the run's log (execConn) and sends the command.
func (f *Forwarder) SubscribeLogCommands(ctx context.Context) error {
	if err := subscribeCmd(ctx, f, msg.TopicFilterCmdLogListen, "log.listen", f.onListen); err != nil {
		return err
	}
	if err := subscribeCmd(ctx, f, msg.TopicFilterCmdLogStop, "log.stop", f.onStop); err != nil {
		return err
	}
	if err := subscribeCmd(ctx, f, msg.TopicFilterCmdLogRequest, "log.request", f.onReplay); err != nil {
		return err
	}
	if err := subscribeCmd(ctx, f, msg.TopicFilterCmdLogSearch, "log.search", f.onSearch); err != nil {
		return err
	}
	return subscribeCmd(ctx, f, msg.TopicFilterCmdLogGrep, "log.grep", f.onGrepMsg)
}

// subscribeCmd subscribes handle to topic, decoding each payload as T.
func subscribeCmd[T any](ctx context.Context, f *Forwarder, topic, name string, handle func(T)) error {
	if err := f.bus.Subscribe(ctx, topic, "", func(m core.InboundMessage) {
		var cmd T
		if err := wire.Decode(m.Data, &cmd); err != nil {
			f.logger.Warn("forwarder: bad "+name, "err", err)
			return
		}
		handle(cmd)
	}); err != nil {
		return fmt.Errorf("forwarder: subscribe %s: %w", name, err)
	}
	return nil
}

func (f *Forwarder) onListen(cmd msg.LogListenCmd) {
	if cmd.ExecutionID == "" {
		return
	}
	// Connected gate: viewers are tracked only while the daemon is
	// connected, so an offline runner never accumulates phantom viewers.
	connID, ok := f.execConn(cmd.OrgID, cmd.RunnerID, cmd.ExecutionID, cmd.Daemon)
	if !ok {
		return
	}
	sub, old := f.upsertViewer(cmd.OrgID, cmd.RunnerID, cmd.ExecutionID, cmd.ViewerID, connID)
	if sub == nil {
		return // a subscription on this connection already serves the viewers
	}
	if old != nil {
		f.unsubscribe(cmd.OrgID, cmd.RunnerID, old)
	}
	id, err := f.sender.Command(connID, wsserver.Command{
		Type:    daemon.TypeLogSubscribe,
		Data:    daemon.LogSubscribe{ExecutionID: cmd.ExecutionID, FromLine: cmd.FromLine, Follow: true},
		Timeout: -1, // ends with its result: unsubscribed, or the run finished
		OnFrame: func(typ string, data json.RawMessage) {
			if typ == daemon.TypeLogLines {
				f.publishLines(cmd.OrgID, cmd.ExecutionID, data)
			}
		},
		OnResult: func(_ json.RawMessage, err error) {
			f.endSubscription(cmd.OrgID, cmd.ExecutionID, sub)
			if refusal, ok := errors.AsType[*daemon.ErrorInfo](err); ok {
				f.logger.Info("forwarder: log subscription refused", "executionId", cmd.ExecutionID,
					"code", refusal.Code, "message", refusal.Message)
			}
		},
	})
	if err != nil {
		f.logger.Warn("forwarder: log:subscribe", "connId", connID, "err", err)
		f.endSubscription(cmd.OrgID, cmd.ExecutionID, sub)
		return
	}
	f.mu.Lock()
	sub.id = id
	ended := sub.ended
	f.mu.Unlock()
	if ended {
		f.cancel(connID, id)
	}
}

func (f *Forwarder) onStop(cmd msg.LogStopCmd) {
	if cmd.ExecutionID == "" {
		return
	}
	ev, last := f.removeViewer(cmd.OrgID, cmd.ExecutionID, cmd.ViewerID)
	if last {
		f.unsubscribe(ev.orgID, ev.runnerID, ev.sub)
	}
}

// unsubscribe ends sub on its connection. A connection that has gone away
// took its subscriptions with it, so there is nothing to end.
func (f *Forwarder) unsubscribe(orgID, runnerID string, sub *subscription) {
	if sub == nil {
		return
	}
	f.mu.Lock()
	id := sub.id
	sub.ended = id == ""
	f.mu.Unlock()
	if id == "" || !slices.Contains(f.sender.RunnerConns(orgID, runnerID), sub.connID) {
		return
	}
	f.cancel(sub.connID, id)
}

// cancel ends the streaming command id on connID.
func (f *Forwarder) cancel(connID, id string) {
	if err := f.sender.Send(connID, daemon.TypeCancel, daemon.Cancel{Command: id}); err != nil {
		f.logger.Debug("forwarder: cancel", "connId", connID, "err", err)
	}
}

// endSubscription forgets sub once its result came (or it was never sent),
// so the next listen opens a new one.
func (f *Forwarder) endSubscription(orgID, executionID string, sub *subscription) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if ev := f.viewers[viewerKey{orgID, executionID}]; ev != nil && ev.sub == sub {
		ev.sub = nil
	}
}

// upsertViewer records (or refreshes the lease of) a viewer for an
// execution. When no subscription on connID serves the execution's viewers it
// installs a new one and returns it (sub), with the one it replaces (old,
// still open on another connection); otherwise both are nil.
func (f *Forwarder) upsertViewer(orgID, runnerID, executionID, viewerID, connID string) (sub, old *subscription) {
	now := f.clock.Now()
	f.mu.Lock()
	defer f.mu.Unlock()

	key := viewerKey{orgID, executionID}
	ev := f.viewers[key]
	if ev == nil {
		ev = &execViewers{leases: make(map[string]time.Time)}
		f.viewers[key] = ev
	}
	ev.orgID, ev.runnerID = orgID, runnerID
	ev.leases[viewerID] = now.Add(f.expiry)
	if ev.sub != nil && ev.sub.connID == connID {
		return nil, nil
	}
	old = ev.sub
	ev.sub = &subscription{connID: connID}
	return ev.sub, old
}

// removeViewer drops one viewer (explicit cmd.log.stop). last is true iff the
// execution's live-viewer count just dropped 1→0: the caller should send
// cancel for ev.sub. Tolerant of unmatched stops (duplicate
// publishes, a viewer this hub never tracked): never fires a spurious edge.
func (f *Forwarder) removeViewer(orgID, executionID, viewerID string) (ev execViewers, last bool) {
	now := f.clock.Now()
	f.mu.Lock()
	defer f.mu.Unlock()

	key := viewerKey{orgID, executionID}
	cur, ok := f.viewers[key]
	if !ok {
		return execViewers{}, false
	}
	before := liveCount(cur.leases, now)
	delete(cur.leases, viewerID)
	after := liveCount(cur.leases, now)
	if len(cur.leases) == 0 {
		delete(f.viewers, key)
	}
	return execViewers{orgID: cur.orgID, runnerID: cur.runnerID, sub: cur.sub}, before > 0 && after == 0
}

// liveCount returns how many leases have not lapsed as of now.
func liveCount(leases map[string]time.Time, now time.Time) int {
	n := 0
	for _, exp := range leases {
		if exp.After(now) {
			n++
		}
	}
	return n
}

// SweepViewers runs the lease-expiry loop until ctx is cancelled. It mirrors
// the wsserver watchdog pattern (timex timer, no time.Tick in business code).
// On each tick it drops viewers whose lease lapsed; any execution that thereby
// loses its last viewer gets a cancel so the daemon stops shipping bytes for
// a log stream nobody is watching (no log bytes without a viewer).
func (f *Forwarder) SweepViewers(ctx context.Context) {
	timer := f.clock.NewTimer(sweepInterval)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C():
			f.sweepOnce()
			timer.Reset(sweepInterval)
		}
	}
}

// sweepOnce expires lapsed viewer leases and ends the subscription of every
// execution that just lost its last viewer. They are collected under the lock
// and sent after release so a slow Send never holds up other viewers.
func (f *Forwarder) sweepOnce() {
	now := f.clock.Now()
	var stops []execViewers

	f.mu.Lock()
	for key, ev := range f.viewers {
		live := false
		for vID, exp := range ev.leases {
			if exp.After(now) {
				live = true
				continue
			}
			delete(ev.leases, vID)
		}
		if !live {
			stops = append(stops, execViewers{orgID: ev.orgID, runnerID: ev.runnerID, sub: ev.sub})
			delete(f.viewers, key)
		}
	}
	f.mu.Unlock()

	f.pruneOwners()
	for _, ev := range stops {
		f.unsubscribe(ev.orgID, ev.runnerID, ev.sub)
	}
}
