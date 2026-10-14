package httpx

import (
	"errors"
	"log/slog"
	"net/http"
	"net/http/pprof"
	"time"

	"github.com/go-chi/chi/v5"
)

// OpsServerConfig configures the internal ops listener (/healthz, /readyz,
// /metrics, /debug/pprof/). It runs on a port distinct from the public listener so /metrics
// (which exposes per-DB query rates and live connection counts) never faces
// the internet.
type OpsServerConfig struct {
	Addr         string
	ReadTimeout  time.Duration
	Version      string                // reported by /healthz
	Metrics      http.Handler          // /metrics; nil ⇒ not mounted
	ReadyTimeout time.Duration         // total budget for all readiness checks
	ReadyChecks  map[string]ReadyCheck // probed by /readyz
}

// StartOpsServer mounts the ops endpoints on cfg.Addr and runs the http.Server
// on a goroutine. Returns the *http.Server (so the caller can Shutdown it) and
// an error channel that fires on listen failure and closes on shutdown.
//
// An empty Addr disables the listener: it returns (nil, nil).
func StartOpsServer(cfg OpsServerConfig, logger *slog.Logger) (*http.Server, <-chan error) {
	if cfg.Addr == "" {
		return nil, nil
	}
	mux := chi.NewRouter()
	mux.Get("/healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"status":"ok","version":"` + cfg.Version + `"}`))
	})
	mux.Method(http.MethodGet, "/readyz", ReadyHandler(cfg.ReadyTimeout, cfg.ReadyChecks))
	if cfg.Metrics != nil {
		mux.Method(http.MethodGet, "/metrics", cfg.Metrics)
	}
	// Profiles, minus /cmdline: the process arguments are nobody's business.
	mux.HandleFunc("/debug/pprof/", pprof.Index)
	mux.HandleFunc("/debug/pprof/profile", pprof.Profile)
	mux.HandleFunc("/debug/pprof/symbol", pprof.Symbol)
	mux.HandleFunc("/debug/pprof/trace", pprof.Trace)

	srv := &http.Server{
		Addr:              cfg.Addr,
		Handler:           mux,
		ReadHeaderTimeout: cfg.ReadTimeout,
	}
	errCh := make(chan error, 1)
	go func() {
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
		close(errCh)
	}()
	if logger != nil {
		logger.Info("ops server listening", "addr", cfg.Addr)
	}
	return srv, errCh
}
