package orgrepo

import (
	"context"

	orgsqlc "github.com/runwisp/station-backend/internal/db/org/sqlc"
	"github.com/runwisp/station-backend/internal/domain"
)

// InsertTaskTrigger writes a new (source, target, condition) row.
func (r *Repo) InsertTaskTrigger(ctx context.Context, tr domain.TaskTrigger) error {
	cond := string(tr.Condition)
	if cond == "" {
		cond = string(domain.TaskTriggerOnSuccess)
	}
	return r.q.InsertTaskTrigger(ctx, orgsqlc.InsertTaskTriggerParams{
		OrgID:        r.orgID,
		SourceTaskID: tr.SourceTaskID,
		TargetTaskID: tr.TargetTaskID,
		Condition:    cond,
	})
}

// ListTaskTriggersBySource returns triggers fired by sourceTaskID.
func (r *Repo) ListTaskTriggersBySource(ctx context.Context, sourceTaskID string) ([]domain.TaskTrigger, error) {
	rows, err := r.q.ListTaskTriggersBySource(ctx, orgsqlc.ListTaskTriggersBySourceParams{OrgID: r.orgID, SourceTaskID: sourceTaskID})
	if err != nil {
		return nil, err
	}
	return mapRowsOK(rows, toDomainTaskTrigger), nil
}

// DeleteTaskTriggersBySource removes every trigger row whose source is sourceTaskID.
func (r *Repo) DeleteTaskTriggersBySource(ctx context.Context, sourceTaskID string) error {
	return r.q.DeleteTaskTriggersBySource(ctx, orgsqlc.DeleteTaskTriggersBySourceParams{OrgID: r.orgID, SourceTaskID: sourceTaskID})
}

func toDomainTaskTrigger(row orgsqlc.TaskTrigger) domain.TaskTrigger {
	return domain.TaskTrigger{
		SourceTaskID: row.SourceTaskID,
		TargetTaskID: row.TargetTaskID,
		Condition:    domain.TaskTriggerCondition(row.Condition),
	}
}
