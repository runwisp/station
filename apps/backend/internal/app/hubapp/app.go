// Package hubapp is the hub module's composition root: it assembles the WS
// transport, the dispatch/stop consumers, and the bidirectional forwarder
// against already-opened provider ports. Start returns the WS handler for the
// host to mount on the public listener.
package hubapp

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"

	"github.com/go-chi/chi/v5"

	"github.com/runwisp/station-backend/internal/app/appstate"
	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/msg"
	"github.com/runwisp/station-backend/internal/platform/config"
	"github.com/runwisp/station-backend/internal/platform/httpx"
	"github.com/runwisp/station-backend/internal/platform/metrics"
	"github.com/runwisp/station-backend/internal/platform/providers"
	"github.com/runwisp/station-backend/internal/platform/timex"
	"github.com/runwisp/station-backend/internal/platform/wire"
	"github.com/runwisp/station-backend/internal/services/hub/forwarder"
	"github.com/runwisp/station-backend/internal/services/hub/router"
	"github.com/runwisp/station-backend/internal/services/hub/wsserver"
)

// Infra is the set of already-opened provider ports Hub consumes. The host owns
// their lifecycle and closes them.
type Infra struct {
	Metrics   *metrics.Registry
	Stores    appstate.HubStores
	MQ        *providers.Messaging
	OrgOpener core.OrgDBOpener
}

// WSPath is where daemons dial the hub's WebSocket on the public listener.
const WSPath = "/api/v1/runner/ws"

// Hub is an assembled Hub that does not own a listener: the host mounts
// Handler at WSPath on the public listener.
type Hub struct {
	// Handler serves the WS upgrade at WSPath, instrumented.
	Handler http.Handler
	ws      *wsserver.Server
}

// Shutdown drains the hijacked WS connections, which no http.Server.Shutdown
// tracks. Each handler's deferred Unregister then runs, so the
// runner_connections audit rows get their disconnected_at stamp instead of
// leaking as forever-"connected". Call it after the server stops accepting and
// while the bus and state are still open.
func (h *Hub) Shutdown(ctx context.Context) { h.ws.Shutdown(ctx) }

// Start assembles Hub against in: the WS transport, the forwarder and its
// subscriptions, and the dispatch/stop router. Background work runs until ctx
// is done; serving Handler is the caller's job.
func Start(ctx context.Context, logger *slog.Logger, cfg config.HubConfig, in Infra) (*Hub, error) {
	mx := in.Metrics
	clock := timex.System()
	trustedProxies, err := httpx.ParseTrustedProxies(cfg.HTTP.TrustedProxies, clock)
	if err != nil {
		return nil, err
	}
	publisher := in.MQ.Publisher
	// Queue publisher for the terminal-report copy on the dispatch queue; the
	// best-effort publisher above stays the SSE fast path.
	queuePublisher := in.MQ.QueuePublisher

	reg := in.Stores.Registry

	server := wsserver.New(wsserver.Config{
		AuthRequester:      in.MQ.Requester,
		Registry:           reg,
		Dropped:            in.Stores.AuthCache.Dropped,
		Logger:             logger,
		Clock:              clock,
		AuthRequestTimeout: cfg.Hub.AuthRequestTimeout,
		WatchdogInterval:   cfg.Hub.WatchdogInterval,
		HelloTimeout:       cfg.Hub.HelloTimeout,
		CommandTimeout:     cfg.Hub.CommandTimeout,
		Session: wsserver.Session{
			HeartbeatInterval: cfg.Hub.HeartbeatInterval,
			HeartbeatTimeout:  cfg.Hub.HeartbeatTimeout,
			StatsInterval:     cfg.Hub.StatsInterval,
			MaxFrameBytes:     cfg.Hub.MaxFrameBytes,
		},
		SendBufferSize: cfg.Hub.SendBufferSize,
		Metrics:        mx,
		ClientIP:       httpx.ClientIPResolver(trustedProxies, logger),
		Origin:         func(r *http.Request) string { return httpx.RequestOrigin(trustedProxies, r) },
	})

	fwd := forwarder.New(forwarder.Deps{
		Sender:         server,
		Publisher:      publisher,
		QueuePublisher: queuePublisher,
		Requester:      in.MQ.Requester,
		Bus:            in.MQ.Subscriber,
		Logger:         logger,
		Metrics:        mx,
	})
	server.SetInboundHandler(fwd.OnInbound)
	if err := fwd.SubscribeLogCommands(ctx); err != nil {
		return nil, fmt.Errorf("forwarder subscribe: %w", err)
	}
	if err := fwd.SubscribeRunnerCommands(ctx, in.MQ.Replier); err != nil {
		return nil, fmt.Errorf("forwarder subscribe runner cmds: %w", err)
	}
	if err := fwd.SubscribeServiceCommands(ctx, in.MQ.Consumers, in.MQ.Replier); err != nil {
		return nil, fmt.Errorf("forwarder subscribe service cmds: %w", err)
	}
	// Lease-expiry sweep for live-log viewers: drops viewers whose SSE stream
	// vanished without a stop (laptop lid) and tells the daemon to stop
	// stream lines once an execution has no watcher left.
	go fwd.SweepViewers(ctx)

	// A deleted org's daemons lose their sockets; their tokens are gone by the
	// time the purge announces the org again, so they can't come back.
	if err := in.MQ.Subscriber.Subscribe(ctx, msg.TopicFilterEventsOrgDeleted, "", func(m core.InboundMessage) {
		var ev msg.OrgDeletedEvent
		if err := wire.Decode(m.Data, &ev); err != nil {
			logger.Warn("hub: bad org deleted event", "err", err)
			return
		}
		server.CloseOrg(ev.OrgID)
	}); err != nil {
		return nil, fmt.Errorf("subscribe org deleted: %w", err)
	}

	// The daemon's update is acked once the state writer has applied it.
	if err := in.MQ.Subscriber.Subscribe(ctx, msg.TopicExecutionReportDone, "", func(m core.InboundMessage) {
		var done msg.ExecutionReportDone
		if err := wire.Decode(m.Data, &done); err != nil {
			logger.Warn("hub: bad report done", "err", err)
			return
		}
		server.ReportDone(done.OrgID, done.ConnectionID, done.Seq, done.Failed)
	}); err != nil {
		return nil, fmt.Errorf("subscribe report done: %w", err)
	}

	// A revoked token or a deleted runner drops the sockets it authenticated.
	if err := in.MQ.Subscriber.Subscribe(ctx, msg.TopicFilterCmdRunnerDisconnect, "", func(m core.InboundMessage) {
		var cmd msg.RunnerDisconnectCmd
		if err := wire.Decode(m.Data, &cmd); err != nil {
			logger.Warn("hub: bad runner disconnect", "err", err)
			return
		}
		server.CloseRunner(cmd.OrgID, cmd.RunnerID, cmd.TokenHash, cmd.Reason)
	}); err != nil {
		return nil, fmt.Errorf("subscribe runner disconnect: %w", err)
	}

	rtr := router.New(in.MQ.Consumers, server, publisher, cfg.Hub.CmdAckWait, logger, mx)
	go func() {
		if err := rtr.Run(ctx); err != nil && !errors.Is(err, context.Canceled) {
			logger.Error("router exited", "err", err)
		}
	}()

	mux := chi.NewRouter()
	mux.Use(mx.Instrument())
	mux.Method(http.MethodGet, WSPath, server.Handler())
	return &Hub{Handler: mux, ws: server}, nil
}
