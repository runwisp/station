package orgrepo

import (
	"context"

	"github.com/runwisp/station-backend/internal/platform/ptr"

	orgsqlc "github.com/runwisp/station-backend/internal/db/org/sqlc"
	"github.com/runwisp/station-backend/internal/domain"
)

// MaxExecutionEvents bounds the timeline read; an execution accrues a
// handful of events per lifecycle, so this is generous.
const MaxExecutionEvents = 256

// InsertExecutionEvent appends one timeline row. Callers treat failures as
// best-effort (WARN-log): a missing timeline entry must never fail a state
// transition.
func (r *Repo) InsertExecutionEvent(ctx context.Context, ev domain.ExecutionEvent) error {
	return r.q.InsertExecutionEvent(ctx, orgsqlc.InsertExecutionEventParams{
		OrgID:       r.orgID,
		ID:          ev.ID,
		ExecutionID: ev.ExecutionID,
		Ts:          timeToEpochMS(ev.TS),
		Kind:        string(ev.Kind),
		Detail:      ptr.NilIfZero(ev.Detail),
	})
}

// ListExecutionEventsByExecution returns the timeline oldest-first.
func (r *Repo) ListExecutionEventsByExecution(ctx context.Context, executionID string) ([]domain.ExecutionEvent, error) {
	rows, err := r.q.ListExecutionEventsByExecution(ctx, orgsqlc.ListExecutionEventsByExecutionParams{
		OrgID:       r.orgID,
		ExecutionID: executionID,
		Limit:       MaxExecutionEvents,
	})
	if err != nil {
		return nil, err
	}
	out := make([]domain.ExecutionEvent, len(rows))
	for i, row := range rows {
		out[i] = domain.ExecutionEvent{
			ID:          row.ID,
			ExecutionID: row.ExecutionID,
			TS:          epochMSToTime(row.Ts),
			Kind:        domain.ExecutionEventKind(row.Kind),
			Detail:      ptr.Deref(row.Detail),
		}
	}
	return out, nil
}
