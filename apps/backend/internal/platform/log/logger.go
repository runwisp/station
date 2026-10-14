// Package log builds the process slog.Logger and propagates a per-request
// requestId through context. Logger config (level, format, service tag) is
// driven by config.LogConfig so every module shares the same surface.
package log

import (
	"log/slog"
	"os"
	"strings"

	"github.com/runwisp/station-backend/internal/platform/config"
)

// New returns a slog.Logger writing to os.Stderr in the format requested by
// cfg. Levels: debug|info|warn|error (default info). Format "json" is plain
// slog JSON for log pipelines; anything else renders human-readable colored
// lines (colored unless NO_COLOR is set; no TTY check, see pretty.go).
// A permanent attribute service=cfg.Service is attached when non-empty.
func New(cfg config.LogConfig) *slog.Logger {
	level := parseLevel(cfg.Level)
	var handler slog.Handler
	if strings.EqualFold(cfg.Format, "json") {
		handler = slog.NewJSONHandler(os.Stderr, &slog.HandlerOptions{Level: level})
	} else {
		handler = newPrettyHandler(os.Stderr, level, useColor())
	}
	logger := slog.New(handler)
	if cfg.Service != "" {
		logger = logger.With("service", cfg.Service)
	}
	return logger
}

func parseLevel(s string) slog.Level {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "debug":
		return slog.LevelDebug
	case "warn", "warning":
		return slog.LevelWarn
	case "error", "err":
		return slog.LevelError
	default:
		return slog.LevelInfo
	}
}
