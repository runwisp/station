// Package forwarder bridges the daemon WebSocket and the event bus:
//
//   - hello (its executions)      → events.runner.{orgID}.{runnerID}.inventory
//   - execution:update            → events.execution.{orgID}.{exeID}.update, and
//     the dispatch work queue for running and finished (updates.go)
//   - tasks:sync, upload:request  → API request-reply, answered with a result (relays.go)
//   - service:status alert edges  → events.service.{orgID}.alert (servicecmd.go)
//   - cmd.log.*                   → log:subscribe / log:search / cancel
//     (viewers.go, logs.go)
//   - cmd.service.*, req.service.control → service:apply / control / remove (servicecmd.go)
//   - req.runner.agent            → agent:restart / agent:upgrade (runnercmd.go)
//
// Hub owns the runner WS, so every command acts only while the runner is
// connected.
//
// Live logs are level-triggered: every API SSE handler re-publishes
// cmd.log.listen on each keepalive (~30s) while a browser watches, and
// cmd.log.stop when it leaves. Hub keeps a per-execution viewer set with an
// expiry lease and only touches the WS on count edges: log:subscribe (follow)
// when the count rises 0→1, cancel when it falls to 0, so no log
// bytes flow without a viewer. Because listen is re-asserted every
// keepalive, a hub restart or a daemon reconnect is adopted on the next
// refresh. All of this state is in memory and dies with the connections it
// describes.
package forwarder

import (
	"context"
	"encoding/json"
	"log/slog"
	"sync"
	"time"

	"github.com/runwisp/station-backend/internal/domain"

	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/msg"
	"github.com/runwisp/station-backend/internal/platform/metrics"
	"github.com/runwisp/station-backend/internal/platform/timex"
	"github.com/runwisp/station-backend/internal/protocol/daemon"
	"github.com/runwisp/station-backend/internal/services/hub/wsserver"
)

// DefaultPublishTimeout bounds each inbound-forward publish, so a stalled bus
// can never block the daemon's read loop (which calls OnInbound inline)
// indefinitely.
const DefaultPublishTimeout = 5 * time.Second

// Forwarder owns the bidirectional bridge.
type Forwarder struct {
	sender    wsserver.Sender
	publisher core.EventPublisher
	// reportQueue carries running and finished updates on the dispatch work
	// queue (cmd.execution.report.{orgId}); its publish is the durable
	// hand-off an update is acked after.
	reportQueue core.QueuePublisher
	// requester (optional) carries tasks:sync and upload:request to the API;
	// nil answers them `unavailable`.
	requester core.Requester
	bus       core.Subscriber
	logger    *slog.Logger
	metrics   *metrics.Registry
	clock     timex.Clock
	expiry    time.Duration
	// pubTimeout bounds each inbound-forward publish; see pubCtx.
	pubTimeout time.Duration

	mu      sync.Mutex
	viewers map[viewerKey]*execViewers // execution -> viewer set + its subscription (viewers.go)
	owners  map[ownerKey]string        // execution -> reporting connection (owners.go)
	// orgOwners counts each org's entries in owners.
	orgOwners map[string]int
	greps     map[grepKey]*grepEntry // many-run log:search commands in flight (logs.go)
	relays    map[string]int         // connection -> relays in flight (relays.go)
	liveLog   map[string]*logBudget  // org -> its live log bytes this second (logs.go)
	updates   map[string]*logBudget  // org -> its update events this second (updates.go)
}

// Deps groups Forwarder constructor arguments.
type Deps struct {
	Sender         wsserver.Sender
	Publisher      core.EventPublisher
	QueuePublisher core.QueuePublisher
	Requester      core.Requester
	Bus            core.Subscriber
	Logger         *slog.Logger
	Metrics        *metrics.Registry
	Clock          timex.Clock
	ViewerExpiry   time.Duration
	// PublishTimeout bounds each inbound-forward publish; <= 0 uses
	// DefaultPublishTimeout.
	PublishTimeout time.Duration
}

