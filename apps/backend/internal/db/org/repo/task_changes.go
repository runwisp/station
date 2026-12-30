package orgrepo

import (
	"cmp"
	"context"
	"encoding/json"

	orgsqlc "github.com/runwisp/station-backend/internal/db/org/sqlc"
	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/platform/ptr"
)

// InsertTaskChange adds c to its task's history, then drops all but the
// task's newest keep changes.
func (r *Repo) InsertTaskChange(ctx context.Context, c domain.TaskChange, keep int) error {
	if err := r.q.InsertTaskChange(ctx, orgsqlc.InsertTaskChangeParams{
		OrgID:          r.orgID,
		TaskID:         c.TaskID,
		ID:             c.ID,
		At:             timeToEpochMS(c.At),
		Action:         string(c.Action),
		Fields:         idsJSON(c.Fields),
		SecretsSet:     idsJSON(c.SecretsSet),
		SecretsRemoved: idsJSON(c.SecretsRemoved),
		RestoredFrom:   ptr.NilIfZero(c.RestoredFrom),
		Before:         string(c.Before),
		After:          string(c.After),
	}); err != nil {
		return err
	}
	return r.q.PruneTaskChanges(ctx, orgsqlc.PruneTaskChangesParams{OrgID: r.orgID, TaskID: c.TaskID, Keep: int64(keep)})
}

// ListTaskChanges returns the newest limit changes of taskIDs (one task's
// copies), newest first, without their versions. A change on several copies
// has a row on each and counts once.
func (r *Repo) ListTaskChanges(ctx context.Context, taskIDs []string, limit int) ([]domain.TaskChange, error) {
	rows, err := r.q.ListTaskChanges(ctx, orgsqlc.ListTaskChangesParams{OrgID: r.orgID, TaskIdsJson: idsJSON(taskIDs), Limit: int64(limit)})
	if err != nil {
		return nil, err
	}
	return mapRows(rows, func(row orgsqlc.ListTaskChangesRow) (domain.TaskChange, error) {
		return toDomainTaskChange(orgsqlc.TaskChange{
			TaskID: row.TaskID, ID: row.ID, At: row.At,
			Action: row.Action, Fields: row.Fields, SecretsSet: row.SecretsSet, SecretsRemoved: row.SecretsRemoved,
			RestoredFrom: row.RestoredFrom,
		})
	})
}

// GetTaskChange returns one change of a task with its versions, or
// core.ErrNotFound.
func (r *Repo) GetTaskChange(ctx context.Context, taskID, id string) (domain.TaskChange, error) {
	row, err := r.q.GetTaskChange(ctx, orgsqlc.GetTaskChangeParams{OrgID: r.orgID, TaskID: taskID, ID: id})
	if err != nil {
		return domain.TaskChange{}, mapNotFound(err)
	}
	return toDomainTaskChange(row)
}

// RewriteTaskChanges passes every stored version of a task through rewrite
// and stores the ones it changed (ok).
func (r *Repo) RewriteTaskChanges(ctx context.Context, taskID string, rewrite func(version json.RawMessage) (out json.RawMessage, ok bool)) error {
	rows, err := r.q.ListTaskChangeVersions(ctx, orgsqlc.ListTaskChangeVersionsParams{OrgID: r.orgID, TaskID: taskID})
	if err != nil {
		return err
	}
	for _, row := range rows {
		before, beforeOK := rewrite(json.RawMessage(row.Before))
		after, afterOK := rewrite(json.RawMessage(row.After))
		if !beforeOK && !afterOK {
			continue
		}
		if err := r.q.UpdateTaskChangeVersions(ctx, orgsqlc.UpdateTaskChangeVersionsParams{
			OrgID: r.orgID, TaskID: taskID, ID: row.ID, Before: string(before), After: string(after),
		}); err != nil {
			return err
		}
	}
	return nil
}

func toDomainTaskChange(row orgsqlc.TaskChange) (domain.TaskChange, error) {
	fields, ferr := fromJSON[[]string](&row.Fields)
	set, serr := fromJSON[[]string](&row.SecretsSet)
	removed, rerr := fromJSON[[]string](&row.SecretsRemoved)
	return domain.TaskChange{
		ID:             row.ID,
		TaskID:         row.TaskID,
		At:             epochMSToTime(row.At),
		Action:         domain.TaskChangeAction(row.Action),
		Fields:         fields,
		SecretsSet:     set,
		SecretsRemoved: removed,
		RestoredFrom:   ptr.Deref(row.RestoredFrom),
		Before:         json.RawMessage(row.Before),
		After:          json.RawMessage(row.After),
	}, cmp.Or(ferr, serr, rerr)
}
