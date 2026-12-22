package wire

import (
	"log/slog"

	"github.com/runwisp/station-backend/internal/core"
)

// Handler is a bus handler that decodes each message as T and passes it to
// fn. A payload that doesn't decode is logged as warn and dropped.
func Handler[T any](logger *slog.Logger, warn string, fn func(T)) func(core.InboundMessage) {
	return func(m core.InboundMessage) {
		var v T
		if err := Decode(m.Data, &v); err != nil {
			logger.Warn(warn, "topic", m.Topic, "err", err)
			return
		}
		fn(v)
	}
}
