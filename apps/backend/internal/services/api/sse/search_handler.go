package sse

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"

	"github.com/go-chi/chi/v5"

	"github.com/runwisp/station-backend/internal/auth/middleware"
	"github.com/runwisp/station-backend/internal/logquery"
	"github.com/runwisp/station-backend/internal/platform/timex"
	"github.com/runwisp/station-backend/internal/rbac"
	"github.com/runwisp/station-backend/internal/services/api/logsearch"
)

// maxSearchFilters caps the task and runner filters of one search.
const maxSearchFilters = 200

// SearchHandler serves the org-wide log search stream at
// GET /api/v1/orgs/{orgId}/logs/search?q=&case=&task=…&runner=…&from=&to=&after=
// (from and to bound the run start, unix ms). The done event's next, when
// set, is the after of the next page, which searches only the stored logs
// (logsearch's cursor.go). A query logquery refuses gets
// 422. Then it streams the sources' `source` and `hits` events and one
// `done` event (logsearch's event types); closing the stream cancels the
// search.
//
// logs.read is checked per task: a caller holding it only for some tasks
// searches those, and naming another task is refused.
type SearchHandler struct {
	sources []logsearch.Source
	clock   timex.Clock
	logger  *slog.Logger
}

// NewSearchHandler builds a SearchHandler over the search's sources.
func NewSearchHandler(logger *slog.Logger, sources ...logsearch.Source) *SearchHandler {
	if logger == nil {
		logger = slog.Default()
	}
	return &SearchHandler{sources: sources, clock: timex.System(), logger: logger}
}

func (h *SearchHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	orgID := chi.URLParam(r, "orgId")
	sess, ok := middleware.SessionFromContext(r.Context())
	if !ok {
		writeJSONError(w, http.StatusUnauthorized, "not signed in")
		return
	}
	if sess.ActiveOrgID == "" || sess.ActiveOrgID != orgID {
		writeJSONError(w, http.StatusForbidden, "not a member of this organization")
		return
	}
	req, status, msg := parseSearch(r, orgID)
	if status != 0 {
		writeJSONError(w, status, msg)
		return
	}
	all, scoped := rbac.LogReadTasks(sess.Permissions)
	if !all {
		if len(req.Tasks) == 0 {
			req.Tasks = scoped
		}
		if len(req.Tasks) == 0 {
			writeJSONError(w, http.StatusForbidden, "missing permission: "+permissionLogsRead)
			return
		}
		for _, id := range req.Tasks {
			taskParam := func(name string) string {
				if name == "taskId" {
					return id
				}
				return ""
			}
			if !middleware.Permitted(r.Context(), nil, nil, sess, permissionLogsRead, taskParam) {
				writeJSONError(w, http.StatusForbidden, "missing permission: "+permissionLogsRead+" on task "+id)
				return
			}
		}
	}

