package sse

import (
	"log/slog"

	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/msg"
)

// Broker fans live ExecutionLogEvent messages out to per-execution viewer
// channels. The API module opens one best-effort subscription at startup and
// demultiplexes by LogStreamKey(orgID, executionID): viewers come and go
// without re-subscribing on the wire. The org is part of the key because the
// hub stamps each event with the org of the daemon that sent it: a daemon
// naming another org's execution must not reach that org's viewers.
//
// Lost frames are tolerable: the persisted record lives in the daemon's local
// buffer and in log-archive storage. Backfill by request when the live tail has
// gaps.
type Broker = EventBroker[msg.ExecutionLogEvent]

// NewBroker wires a Broker. Call Start to open the subscription:
// the broker does not subscribe in the constructor so callers can register
// the dependency before the bus is reachable. bus is the
// core.Subscriber backing the event bus.
func NewBroker(bus core.Subscriber, logger *slog.Logger) *Broker {
	return newEventBroker(bus, logger, "broker", 64, msg.TopicExecutionLog, func(ev msg.ExecutionLogEvent) string {
		return LogStreamKey(ev.OrgID, ev.ExecutionID)
	})
}

// LogStreamKey is the Broker key a viewer of executionID in orgID subscribes
// under.
func LogStreamKey(orgID, executionID string) string {
	return orgID + "/" + executionID
}
