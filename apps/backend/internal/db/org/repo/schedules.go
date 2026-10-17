package orgrepo

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	orgsqlc "github.com/runwisp/station-backend/internal/db/org/sqlc"
	"github.com/runwisp/station-backend/internal/domain"
)

// InsertSchedule writes a new schedule row attached to taskID.
func (r *Repo) InsertSchedule(ctx context.Context, s domain.Schedule) (domain.Schedule, error) {
	inputValuesStr, err := mapToJSONString(s.InputValues)
	if err != nil {
		return domain.Schedule{}, fmt.Errorf("encode input_values: %w", err)
	}
	row, err := r.q.InsertSchedule(ctx, orgsqlc.InsertScheduleParams{
		OrgID:       r.orgID,
		ID:          s.ID,
		TaskID:      s.TaskID,
		Cron:        s.Cron,
		Timezone:    s.Timezone,
		Enabled:     boolToInt64(s.Enabled),
		InputValues: inputValuesStr,
		FromSdk:     boolToInt64(s.FromSDK),
		NextRunAt:   nullableTimeToEpochMS(s.NextRunAt),
		UpdatedAt:   timeToEpochMS(s.UpdatedAt),
	})
	if err != nil {
		return domain.Schedule{}, err
	}
	return toDomainSchedule(row)
}

// ListSchedulesByTaskID returns every schedule attached to taskID.
func (r *Repo) ListSchedulesByTaskID(ctx context.Context, taskID string) ([]domain.Schedule, error) {
	rows, err := r.q.ListSchedulesByTaskID(ctx, orgsqlc.ListSchedulesByTaskIDParams{OrgID: r.orgID, TaskID: taskID})
	if err != nil {
		return nil, err
	}
	return mapRows(rows, toDomainSchedule)
}

// UpdateSchedule rewrites the mutable fields (enabled, input values,
// next_run_at) of an existing schedule row in place, keeping its id.
func (r *Repo) UpdateSchedule(ctx context.Context, s domain.Schedule) (domain.Schedule, error) {
	inputValuesStr, err := mapToJSONString(s.InputValues)
	if err != nil {
		return domain.Schedule{}, fmt.Errorf("encode input_values: %w", err)
	}
	row, err := r.q.UpdateSchedule(ctx, orgsqlc.UpdateScheduleParams{
		OrgID:       r.orgID,
		Enabled:     boolToInt64(s.Enabled),
		InputValues: inputValuesStr,
		NextRunAt:   nullableTimeToEpochMS(s.NextRunAt),
		UpdatedAt:   timeToEpochMS(s.UpdatedAt),
		ID:          s.ID,
		FromSdk:     boolToInt64(s.FromSDK),
	})
	if err != nil {
		return domain.Schedule{}, err
	}
	return toDomainSchedule(row)
}

// DeleteSchedule removes one schedule but keeps the executions it fired:
// they are detached first, because schedule_id cascades on delete.
func (r *Repo) DeleteSchedule(ctx context.Context, id string) error {
	if err := r.q.DetachExecutionsFromSchedule(ctx, orgsqlc.DetachExecutionsFromScheduleParams{OrgID: r.orgID, ScheduleID: &id}); err != nil {
		return fmt.Errorf("detach executions: %w", err)
	}
	return r.q.DeleteScheduleByID(ctx, orgsqlc.DeleteScheduleByIDParams{OrgID: r.orgID, ID: id})
}

