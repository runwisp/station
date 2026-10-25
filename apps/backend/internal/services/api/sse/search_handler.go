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

	flusher, ok := prepSSEStream(w, h.logger)
	if !ok {
		return
	}
	start := h.clock.Now()
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	m := logsearch.NewMerger(logsearch.DefaultMaxHits, cancel, func(event string, data any) {
		writeEvent(w, flusher, event, data)
	})
	truncated := logsearch.Run(ctx, req, m, h.sources...)
	writeEvent(w, flusher, logsearch.EventDone, logsearch.DoneEvent{
		Truncated: truncated,
		ElapsedMs: h.clock.Since(start).Milliseconds(),
		Next:      m.Next(),
	})
}

// parseSearch reads the query string. status is non-zero, with msg, for a
// request to refuse.
func parseSearch(r *http.Request, orgID string) (req logsearch.Request, status int, msg string) {
	qs := r.URL.Query()
	req = logsearch.Request{OrgID: orgID, Text: qs.Get("q"), Tasks: qs["task"], Runners: qs["runner"]}
	if len(req.Tasks) > maxSearchFilters || len(req.Runners) > maxSearchFilters {
		return req, http.StatusBadRequest, fmt.Sprintf("at most %d tasks and %d runners", maxSearchFilters, maxSearchFilters)
	}
	var err error
	if v := qs.Get("case"); v != "" {
		if req.CaseSensitive, err = strconv.ParseBool(v); err != nil {
			return req, http.StatusBadRequest, "case must be true or false"
		}
	}
	for _, b := range []struct {
		name string
		dst  *int64
	}{{"from", &req.Since}, {"to", &req.Until}} {
		if v := qs.Get(b.name); v != "" {
			if *b.dst, err = strconv.ParseInt(v, 10, 64); err != nil || *b.dst < 0 {
				return req, http.StatusBadRequest, b.name + " must be a unix time in milliseconds"
			}
		}
	}
	if v := qs.Get("after"); v != "" {
		c, err := logsearch.ParseIndexCursor(v)
		if err != nil {
			return req, http.StatusBadRequest, err.Error()
		}
		req.After = &c
	}
	// Parse's errors are logquery.ParseErrors, written to be shown as is.
	if req.Query, err = logquery.Parse(req.Text, req.CaseSensitive); err != nil {
		return req, http.StatusUnprocessableEntity, err.Error()
	}
	return req, 0, ""
}

// writeEvent writes one named SSE event. A failed write is ignored: the
// client left, which ends the request's context and the search with it.
func writeEvent(w http.ResponseWriter, flusher http.Flusher, event string, v any) {
	body, err := json.Marshal(v)
	if err != nil {
		return
	}
	if _, err := fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event, body); err != nil {
		return
	}
	flusher.Flush()
}
