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

