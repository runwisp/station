package runshandlers

import (
	"context"
	"net/http"
	"slices"

	"github.com/danielgtaylor/huma/v2"

	"github.com/runwisp/station-backend/internal/auth/middleware"
	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/rbac"
	"github.com/runwisp/station-backend/internal/services/api/dispatchmgmt"
)

// BulkInput is the shared request envelope for every bulk operation: an
// explicit list of execution IDs scoped to the org. maxItems bounds a single
// request: the dashboard drives these from a page-sized checkbox selection,
// so a few hundred is ample and caps per-request work (one op/publish per ID).
type BulkInput struct {
	OrgID string `path:"orgId"`
	Body  struct {
		ExecutionIDs []string `json:"runIds" minItems:"1" maxItems:"500" doc:"Run IDs to operate on"`
	}
}

// BulkItemDTO is one execution's outcome in a bulk response.
type BulkItemDTO struct {
	ExecutionID    string `json:"runId"`
	Outcome        string `json:"outcome" enum:"ok,skipped,not_found,forbidden"`
	NewExecutionID string `json:"newRunId,omitempty" doc:"rerun only: the freshly-enqueued run"`
	Reason         string `json:"reason,omitempty" doc:"why the run wasn't changed (skipped, not_found or forbidden), for people to read"`
}

// BulkOutput returns a per-ID outcome plus an applied count for a quick toast.
type BulkOutput struct {
	Body struct {
		Applied int           `json:"applied" doc:"How many runs the operation actually changed"`
		Results []BulkItemDTO `json:"results"`
	}
}

// bulkFn is one of the dispatchmgmt bulk methods (same signature for all four).
type bulkFn func(ctx context.Context, orgID string, ids []string) ([]dispatchmgmt.BulkItemResult, error)

func registerBulk(api huma.API, deps Deps) {
	ops := []struct {
		id, path, summary, desc, perm string
		// inputs: the tasks the caller may choose input values for (nil:
		// all); only rerun reads it.
		fn func(s *dispatchmgmt.Service, inputs *domain.TaskScope) bulkFn
	}{
		{
			id: "runs-bulk-rerun", path: "rerun",
			summary: "Run again",
			desc:    "Re-enqueues each terminal run as a fresh manual run reusing its task, input values, and priority. A run whose input values differ from the task's own is forbidden without tasks.run.inputs on its task. Skipped: non-terminal runs, runs of an out-of-sync task or of a disabled runner, and runs whose input values the task's parameters no longer accept.",
			perm:    "tasks.run.start",
			fn: func(s *dispatchmgmt.Service, inputs *domain.TaskScope) bulkFn {
				return func(ctx context.Context, orgID string, ids []string) ([]dispatchmgmt.BulkItemResult, error) {
					return s.BulkRerun(ctx, orgID, ids, inputs)
				}
			},
		},
		{
			id: "runs-bulk-cancel", path: "cancel",
			summary: "Cancel runs",
			desc:    "Stops each run that has not finished. Already-terminal rows are skipped.",
			perm:    "tasks.run.stop",
			fn:      func(s *dispatchmgmt.Service, _ *domain.TaskScope) bulkFn { return s.BulkCancel },
		},
		{
			id: "runs-bulk-delete", path: "delete",
			summary: "Delete runs",
			desc:    "Soft-deletes each terminal run (hidden from the run lists, restorable until the retention cascade reclaims it). Non-terminal rows are skipped.",
			perm:    "tasks.run.delete",
			fn:      func(s *dispatchmgmt.Service, _ *domain.TaskScope) bulkFn { return s.BulkDelete },
		},
		{
			id: "runs-bulk-restore", path: "restore",
			summary: "Restore deleted runs",
			desc:    "Clears the soft-delete flag, returning each run to the run lists.",
			perm:    "tasks.run.delete",
			fn:      func(s *dispatchmgmt.Service, _ *domain.TaskScope) bulkFn { return s.BulkRestore },
		},
	}

	for _, op := range ops {
		op := op
		huma.Register(api, huma.Operation{
			OperationID: op.id,
			Method:      http.MethodPost,
			Path:        "/api/v1/orgs/{orgId}/runs/bulk/" + op.path,
			Summary:     op.summary,
			Description: op.desc,
			Tags:        []string{"runs"},
			Metadata: map[string]any{
				middleware.MetaPermissions: []string{op.perm},
				middleware.MetaScopedList:  true,
			},
		}, func(ctx context.Context, in *BulkInput) (*BulkOutput, error) {
			forbidden, err := deps.Service.ForbiddenByScope(ctx, in.OrgID, in.Body.ExecutionIDs, middleware.TaskScopeFrom(ctx))
			if err != nil {
				return nil, mapErr(err)
			}
			ids := slices.DeleteFunc(slices.Clone(in.Body.ExecutionIDs), func(id string) bool { return forbidden[id] })
			sess, _ := middleware.SessionFromContext(ctx)
			inputs := rbac.TaskScope(sess.Permissions, permInputs)
			results, err := op.fn(deps.Service, inputs)(ctx, in.OrgID, ids)
			if err != nil {
				return nil, mapErr(err)
			}
			return toBulkOutput(mergeForbidden(in.Body.ExecutionIDs, forbidden, results)), nil
		})
	}
}

// mergeForbidden puts a forbidden result for each forbidden id back among the
// operation's results (one per allowed id, in order), keeping input order.
func mergeForbidden(ids []string, forbidden map[string]bool, results []dispatchmgmt.BulkItemResult) []dispatchmgmt.BulkItemResult {
	if len(forbidden) == 0 {
		return results
	}
	out := make([]dispatchmgmt.BulkItemResult, 0, len(ids))
	for _, id := range ids {
		if forbidden[id] {
			out = append(out, dispatchmgmt.BulkItemResult{ExecutionID: id, Outcome: dispatchmgmt.BulkOutcomeForbidden, Reason: "outside your access"})
			continue
		}
		out = append(out, results[0])
		results = results[1:]
	}
	return out
}

func toBulkOutput(results []dispatchmgmt.BulkItemResult) *BulkOutput {
	out := &BulkOutput{}
	out.Body.Results = make([]BulkItemDTO, len(results))
	for i, r := range results {
		if r.Outcome == dispatchmgmt.BulkOutcomeOK {
			out.Body.Applied++
		}
		out.Body.Results[i] = BulkItemDTO{
			ExecutionID:    r.ExecutionID,
			Outcome:        string(r.Outcome),
			NewExecutionID: r.NewExecutionID,
			Reason:         r.Reason,
		}
	}
	return out
}
