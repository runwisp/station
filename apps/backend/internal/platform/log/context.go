package log

import (
	"context"
	"log/slog"

	"github.com/runwisp/station-backend/internal/util"
)

type ctxKey int

const requestIDKey ctxKey = 0

// WithRequestID stores id under a private context key.
func WithRequestID(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, requestIDKey, id)
}

// RequestID returns the request id stored in ctx, or "".
func RequestID(ctx context.Context) string {
	v, _ := ctx.Value(requestIDKey).(string)
	return v
}

// FromContext returns slog.Default(), with the requestId from ctx attached
// when there is one.
func FromContext(ctx context.Context) *slog.Logger {
	l := slog.Default()
	if id := RequestID(ctx); id != "" {
		l = l.With("requestId", id)
	}
	return l
}

// NewRequestID returns a fresh ULID string.
func NewRequestID() string {
	return util.NewULID()
}
