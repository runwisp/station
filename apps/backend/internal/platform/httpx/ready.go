package httpx

import (
	"context"
	"encoding/json"
	"net/http"
	"sort"
	"time"
)

// ReadyCheck probes one dependency; it returns nil when healthy. main wires the
// readiness probes (e.g. platform-DB SELECT 1) as closures (constructing
// closures in main is wiring, so this keeps handlers free of internal/db per
// the depguard layering rules).
type ReadyCheck func(context.Context) error

// ReadyHandler returns an http.Handler that runs every check under a shared
// timeout and reports readiness. 200 {"status":"ready"} when all pass; 503
// with the per-component status map otherwise. Empty checks ⇒ always ready.
//
// Unlike /healthz (cheap liveness), this is the restart signal: a process
// whose backing dependency has died reports not-ready so a process supervisor
// can act on it.
func ReadyHandler(timeout time.Duration, checks map[string]ReadyCheck) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), timeout)
		defer cancel()

		components := make(map[string]string, len(checks))
		failed := make([]string, 0)
		for name, check := range checks {
			if err := check(ctx); err != nil {
				components[name] = err.Error()
				failed = append(failed, name)
			} else {
				components[name] = "ok"
			}
		}
		sort.Strings(failed)

		status := http.StatusOK
		body := map[string]any{"status": "ready", "components": components}
		if len(failed) > 0 {
			status = http.StatusServiceUnavailable
			body["status"] = "not ready"
			body["failed"] = failed
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(body)
	})
}
