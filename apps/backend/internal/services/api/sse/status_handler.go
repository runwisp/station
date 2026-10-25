package sse

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/runwisp/station-backend/internal/auth/middleware"
	"github.com/runwisp/station-backend/internal/msg"
)

// permissionTasksRead gates the service-status SSE endpoint, checked the way
// the huma Permissions middleware checks the snapshot GET: a task-scoped
// ("tasks.[id].read") or runner-scoped grant for this task counts too.
const permissionTasksRead = "tasks.read"

// ServiceStatusSubscriber is the slice of ServiceStatusBroker the handler needs.
// Pulling it out keeps tests off the live bus.
type ServiceStatusSubscriber interface {
	Subscribe(orgID string) (<-chan msg.ServiceStatusEvent, func())
}

// ServiceTaskKeyResolver maps a station task ULID to the key the daemon reports
// its service:status under: bare name for a TOML-synced service, the ULID for a
// station-declared one (taskmgmt.Service.ServiceTaskKey satisfies this). Injected
// as an interface so the name→ULID translation lives in the API/business layer,
// not Hub (which is DB-free).
//
// TaskRunnerID resolves the task's runner for runner-scoped task grants (see
// middleware.TaskRunners).
type ServiceTaskKeyResolver interface {
	ServiceTaskKey(ctx context.Context, orgID, taskID string) (string, error)
	TaskRunnerID(ctx context.Context, orgID, taskID string) (string, error)
}

// ServiceStatusHandler serves the per-task service-status SSE stream at
// GET /api/v1/orgs/{orgId}/tasks/{taskId}/service/status/stream. Each `data:`
// frame is a ServiceStatusEvent JSON for the watched task; an empty
// `: keepalive` comment paces the heartbeat under the proxy idle timeout. The
// dashboard seeds from the snapshot GET, then applies these live patches.
type ServiceStatusHandler struct {
	broker    ServiceStatusSubscriber
	resolver  ServiceTaskKeyResolver
	logger    *slog.Logger
	keepalive time.Duration // overridable for tests
}

// NewServiceStatusHandler builds a ServiceStatusHandler.
func NewServiceStatusHandler(broker ServiceStatusSubscriber, resolver ServiceTaskKeyResolver, logger *slog.Logger) *ServiceStatusHandler {
	if logger == nil {
		logger = slog.Default()
	}
	return &ServiceStatusHandler{broker: broker, resolver: resolver, logger: logger, keepalive: keepaliveInterval}
}

// ServeHTTP streams live service-status patches for one task in the active org.
func (h *ServiceStatusHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	orgID := chi.URLParam(r, "orgId")
	taskID := chi.URLParam(r, "taskId")
	if orgID == "" || taskID == "" {
		writeJSONError(w, http.StatusBadRequest, "missing path parameter")
		return
	}

	// A nil resolver must stay a nil interface for authorizeSSE.
	var tasks middleware.TaskRunners
	if h.resolver != nil {
		tasks = h.resolver
	}
	if _, ok := authorizeSSE(w, r, orgID, permissionTasksRead, tasks, nil); !ok {
		return
	}

	flusher, ok := prepSSEStream(w, h.logger)
	if !ok {
		return
	}

	ctx := r.Context()

	// Resolve the daemon-reported key for this task ONCE per stream (bare name for
	// a TOML-synced service, ULID for a station-declared one). Live frames arrive
	// keyed by that value, while the URL carries the station ULID: matching per
	// event would mean a DB read per frame, which the cost rules forbid. On a
	// resolve error (task gone, transient DB blip) fall back to the ULID: a synced
	// service simply sees no live patches until reconnect, never a wrong task's.
	//
	// A bare service name is only unique per runner, so frames must also come
	// from the task's runner: two runners can each run a service called "web".
	// If the runner can't be resolved, no frame matches.
	watchedKey := taskID
	watchRunner, watchedRunner := false, ""
	if h.resolver != nil {
		if key, err := h.resolver.ServiceTaskKey(ctx, orgID, taskID); err != nil {
			h.logger.Warn("sse service-status: resolving task key failed, falling back to task id", "err", err, "taskId", taskID)
		} else {
			watchedKey = key
		}
		watchRunner = true
		if rid, err := h.resolver.TaskRunnerID(ctx, orgID, taskID); err != nil {
			h.logger.Warn("sse service-status: resolving task runner failed, no live patches", "err", err, "taskId", taskID)
		} else {
			watchedRunner = rid
		}
	}

	events, unsubscribe := h.broker.Subscribe(orgID)
	defer unsubscribe()

	ticker := time.NewTicker(h.keepalive)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case ev, ok := <-events:
			if !ok {
				return
			}
			if ev.TaskID != watchedKey || (watchRunner && (watchedRunner == "" || ev.RunnerID != watchedRunner)) {
				continue // org-scoped stream; forward only the watched task.
			}
			// Restamp the station ULID so the dashboard sees the same task identity it
			// seeded from the snapshot GET, regardless of the daemon-side key.
			ev.TaskID = taskID
			if !writeDataFrame(w, flusher, ev) {
				return
			}
		case <-ticker.C:
			if _, err := fmt.Fprint(w, ": keepalive\n\n"); err != nil {
				return
			}
			flusher.Flush()
		}
	}
}
