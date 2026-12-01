package runshandlers

// logsearch.go mounts the two log full-text search endpoints. A log the
// station stores (an archive, or a streamed run's chunks) is grepped here;
// otherwise the owning runner greps its on-disk log (the protocol's
// log:search command):
//
//   - per-execution: the stored log, else one round-trip to the runner.
//   - task-scoped: walks the task's recent executions newest-first and
//     aggregates the hits up to a budget. Executions whose log is only on an
//     offline runner are skipped. An opaque cursor resumes a partial scan.
//
// Both live in this package because the task-scoped variant needs the same
// dispatchmgmt.Service (execution listing) and Registry (liveness) the rest of
// the executions handlers already carry; mounting it from taskshandlers would
// duplicate those wires.

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"

	"github.com/danielgtaylor/huma/v2"

	"github.com/runwisp/station-backend/internal/auth/middleware"
	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/msg"
	"github.com/runwisp/station-backend/internal/services/api/dispatchmgmt"
	"github.com/runwisp/station-backend/internal/services/api/logsearch"
)

// defaultSearchLimit is the hit budget when the caller omits limit. Matches the
// daemon's logsearch.DefaultMaxHits.
const defaultSearchLimit = 200

// maxSearchLimit caps the hit budget. Matches the daemon's MaxHitsCeiling so a
// single request can never ask the runner to grep without bound.
const maxSearchLimit = 1000

// maxTaskSearchExecutions bounds how many recent executions a single task-scoped
// request will grep, capping the per-request fan-out of daemon round-trips. A
// scan that needs more emits a cursor to continue.
const maxTaskSearchExecutions = 25

// Searcher runs one per-execution log grep via the daemon round-trip.
// Implemented by *logsearch.Service; an interface so handler tests can stub the
// round-trip. May be nil for gen-openapi.
type Searcher interface {
	Search(ctx context.Context, in logsearch.Input) (logsearch.Result, error)
}

func registerLogSearch(api huma.API, deps Deps) {
	huma.Register(api, huma.Operation{
		OperationID: "runs-logs-search",
		Method:      http.MethodGet,
		Path:        "/api/v1/orgs/{orgId}/runners/{runnerId}/runs/{runId}/logs/search",
		Summary:     "Full-text search one run's log",
		Description: "Greps a single run's log for matching lines: the copy stored on the station once the run ended, otherwise the runner's on-disk log. Pass regex=true to treat q as an RE2 pattern. When the page does not reach the end, nextLine is the resume cursor (pass back as fromLine); exhausted is true once the whole log was scanned; a stored log is searched up to its first 512 MiB. 504 when the runner has to answer and does not reply (offline or too old).",
		Tags:        []string{"runs"},
		Metadata: map[string]any{
			middleware.MetaPermissions: []string{"logs.read"},
		},
	}, func(ctx context.Context, in *LogSearchInput) (*LogSearchOutput, error) {
		q := logsearch.Input{
			OrgID:         in.OrgID,
			RunnerID:      in.RunnerID,
			ExecutionID:   in.ExecutionID,
			Query:         in.Q,
			Regex:         in.Regex,
			CaseSensitive: in.CaseSensitive,
			Limit:         clampSearchLimit(in.Limit),
			FromLine:      in.FromLine,
		}
		res, stored, err := searchStored(ctx, deps, q)
		if !stored && err == nil {
			res, err = deps.Search.Search(ctx, q)
		}
		if err != nil {
			return nil, mapErr(err)
		}
		out := &LogSearchOutput{}
		out.Body.Hits = make([]LogLineDTO, 0, len(res.Hits))
		for _, ln := range res.Hits {
			out.Body.Hits = append(out.Body.Hits, LogLineDTO{
				N:         ln.N,
				Ts:        ln.Ts,
				Stream:    ln.Stream,
				Text:      ln.Text,
				Continued: ln.Continued,
				Truncated: ln.Truncated,
			})
		}
		out.Body.NextLine = res.NextLine
		out.Body.Exhausted = res.Exhausted
		return out, nil
	})
}

func registerTaskLogSearch(api huma.API, deps Deps) {
	huma.Register(api, huma.Operation{
		OperationID: "tasks-logs-search",
		Method:      http.MethodGet,
		Path:        "/api/v1/orgs/{orgId}/tasks/{taskId}/logs/search",
		Summary:     "Full-text search a task's recent run logs",
		Description: "Greps the task's recent runs (newest first) for matching lines, aggregating hits across runs up to the limit. Stored logs are searched on the station; a run whose log is only on an offline runner is skipped. nextCursor resumes a partial scan; it is empty once exhausted. scannedRuns counts runs actually grepped.",
		Tags:        []string{"tasks"},
		Metadata: map[string]any{
			middleware.MetaPermissions: []string{"logs.read"},
		},
	}, func(ctx context.Context, in *TaskLogSearchInput) (*TaskLogSearchOutput, error) {
		return runTaskLogSearch(ctx, deps, in)
	})
}

// runTaskLogSearch walks the task's recent executions newest-first, grepping
// each one on an online runner, and accumulates hits up to the limit. It does a
// single search round-trip per execution (no within-execution pagination loop)
// to keep the per-request fan-out bounded; when one execution still has more,
// or more executions remain, it emits a cursor to continue.
func runTaskLogSearch(ctx context.Context, deps Deps, in *TaskLogSearchInput) (*TaskLogSearchOutput, error) {
	budget := clampSearchLimit(in.Limit)
	cur, err := decodeSearchCursor(in.Cursor)
	if err != nil {
		return nil, huma.Error400BadRequest("Invalid page cursor.")
	}

	// Most-recent window of executions. The aggregation is bounded to recent
	// runs by design (live/recent only); a deeper history would need indexed log
	// archives, which is out of scope.
	const listWindow = 200
	execs, err := deps.Service.ListTaskExecutions(ctx, in.OrgID, in.TaskID, listWindow)
	if err != nil {
		return nil, mapErr(err)
	}

	online := newOnlineRunnerCache(deps, in.OrgID)
	out := &TaskLogSearchOutput{}
	out.Body.Hits = make([]TaskLogSearchHitDTO, 0, budget)

	// resuming becomes false once we reach the cursor's execution; until then we
	// skip executions newer than where the previous page stopped.
	resuming := cur.ExecID != ""
	var nextCursor searchCursor
	scanned := 0

	for _, e := range execs {
		if int64(len(out.Body.Hits)) >= budget {
			// Budget filled exactly at an execution boundary; resume at the next
			// unscanned execution on the following request.
			nextCursor = searchCursor{ExecID: e.ID, FromLine: 0}
			break
		}
		if resuming {
			if e.ID != cur.ExecID {
				continue
			}
			resuming = false
		}
		if scanned >= maxTaskSearchExecutions {
			nextCursor = searchCursor{ExecID: e.ID, FromLine: 0}
			break
		}
		fromLine := int64(0)
		if e.ID == cur.ExecID {
			// The cursor comes from the client; the protocol takes no negative.
			fromLine = max(cur.FromLine, 0)
		}
		q := logsearch.Input{
			OrgID:         in.OrgID,
			RunnerID:      e.RunnerID,
			ExecutionID:   e.ID,
			Query:         in.Q,
			Regex:         in.Regex,
			CaseSensitive: in.CaseSensitive,
			Limit:         budget - int64(len(out.Body.Hits)),
			FromLine:      fromLine,
		}
		res, stored, serr := searchStored(ctx, deps, q)
		if serr != nil {
			return nil, mapErr(serr)
		}
		if !stored {
			ok, oerr := online.isOnline(ctx, e.RunnerID)
			if oerr != nil {
				return nil, mapErr(oerr)
			}
			if !ok {
				continue // offline runner: its log is unreachable, skip.
			}
			res, serr = deps.Search.Search(ctx, q)
			if errors.Is(serr, core.ErrRunDaemonOffline) {
				continue // the daemon holding this run's log is away, skip.
			}
			if serr != nil {
				return nil, mapErr(serr)
			}
		}
		scanned++
		appendTaskHits(out, e, res.Hits)

		if !res.Exhausted {
			// This execution has more matches than the remaining budget allowed;
			// resume within it next request.
			nextCursor = searchCursor{ExecID: e.ID, FromLine: res.NextLine}
			break
		}
	}

	out.Body.ScannedExecutions = scanned
	out.Body.NextCursor = encodeSearchCursor(nextCursor)
	out.Body.Exhausted = nextCursor.ExecID == ""
	return out, nil
}

// searchStored greps the execution's log where the station stores it (the
// archive, or a streamed run's chunks). stored is false when the station holds
// nothing for it (still running, or the log stays on the runner); the caller
// then asks the daemon, which deletes its local copy once it has uploaded one.
func searchStored(ctx context.Context, deps Deps, in logsearch.Input) (logsearch.Result, bool, error) {
	res, err := deps.Service.SearchStoredLog(ctx, dispatchmgmt.LogDownloadInput{
		OrgID: in.OrgID, RunnerID: in.RunnerID, ExecutionID: in.ExecutionID,
	}, dispatchmgmt.StoredLogSearch{
		Query: in.Query, Regex: in.Regex, CaseSensitive: in.CaseSensitive,
		Limit: in.Limit, FromLine: in.FromLine,
	})
	if errors.Is(err, dispatchmgmt.ErrLogNotAvailable) {
		return logsearch.Result{}, false, nil
	}
	if err != nil {
		return logsearch.Result{}, true, err
	}
	hits := make([]msg.LogLine, 0, len(res.Hits))
	for _, h := range res.Hits {
		// Stored lines already carry their stream prefix, so they read as stdout.
		hits = append(hits, msg.LogLine{N: h.N, Stream: "stdout", Text: h.Text})
	}
	return logsearch.Result{Hits: hits, NextLine: res.NextLine, Exhausted: res.Exhausted}, true, nil
}

// appendTaskHits maps a single execution's daemon hits onto the task-scoped DTO,
// dropping any whose absolute line number duplicates one already collected for
// that execution. The dedup guards the daemon's shared scan engine, whose cursor
// cannot skip line 0, so a budget boundary at the first line can re-emit it.
func appendTaskHits(out *TaskLogSearchOutput, e domain.Execution, hits []msg.LogLine) {
	for _, ln := range hits {
		dup := false
		for _, h := range out.Body.Hits {
			if h.ExecutionID == e.ID && h.N == ln.N {
				dup = true
				break
			}
		}
		if dup {
			continue
		}
		out.Body.Hits = append(out.Body.Hits, TaskLogSearchHitDTO{
			ExecutionID: e.ID,
			RunnerID:    e.RunnerID,
			TaskCounter: e.TaskCounter,
			N:           ln.N,
			Ts:          ln.Ts,
			Stream:      ln.Stream,
			Text:        ln.Text,
			Truncated:   ln.Truncated,
		})
	}
}

// onlineRunnerCache resolves runner liveness once per runner per request. The
// shared RunnerLivenessResolver only answers for pending rows (its banner use
// case), so task search keeps its own simple cache.
type onlineRunnerCache struct {
	deps  Deps
	orgID string
	cache map[string]bool
}

func newOnlineRunnerCache(deps Deps, orgID string) *onlineRunnerCache {
	return &onlineRunnerCache{deps: deps, orgID: orgID, cache: map[string]bool{}}
}

func (c *onlineRunnerCache) isOnline(ctx context.Context, runnerID string) (bool, error) {
	if c.deps.Registry == nil {
		return false, nil
	}
	if v, ok := c.cache[runnerID]; ok {
		return v, nil
	}
	conns, err := c.deps.Registry.ListForOrg(ctx, c.orgID, runnerID)
	if err != nil {
		return false, err
	}
	online := len(conns) > 0
	c.cache[runnerID] = online
	return online, nil
}

// searchCursor is the opaque task-search continuation token: the execution to
// resume at and the within-execution line cursor. An empty ExecID means "start
// from the newest execution" (first page) or "exhausted" (in a response).
type searchCursor struct {
	ExecID   string `json:"e"`
	FromLine int64  `json:"f"`
}

func encodeSearchCursor(c searchCursor) string {
	if c.ExecID == "" {
		return ""
	}
	b, err := json.Marshal(c)
	if err != nil {
		return ""
	}
	return base64.RawURLEncoding.EncodeToString(b)
}

func decodeSearchCursor(s string) (searchCursor, error) {
	if s == "" {
		return searchCursor{}, nil
	}
	b, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil {
		return searchCursor{}, err
	}
	var c searchCursor
	if err := json.Unmarshal(b, &c); err != nil {
		return searchCursor{}, err
	}
	return c, nil
}

func clampSearchLimit(limit int64) int64 {
	if limit <= 0 {
		return defaultSearchLimit
	}
	if limit > maxSearchLimit {
		return maxSearchLimit
	}
	return limit
}
