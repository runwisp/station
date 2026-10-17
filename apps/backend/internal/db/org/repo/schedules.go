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

// ListDueSchedules returns up to `limit` enabled schedules whose next_run_at
// is at or before `now`, ordered by next_run_at ASC.
func (r *Repo) ListDueSchedules(ctx context.Context, now time.Time, limit int) ([]domain.Schedule, error) {
	ms := timeToEpochMS(now)
	rows, err := r.q.ListDueSchedules(ctx, orgsqlc.ListDueSchedulesParams{
		OrgID:     r.orgID,
		NextRunAt: &ms,
		Limit:     int64(limit),
	})
	if err != nil {
		return nil, err
	}
	return mapRows(rows, toDomainSchedule)
}

// ListSchedulesNeedingInit returns up to `limit` enabled schedules whose
// next_run_at has never been set. The worker seeds these with their first
// fire-time on the processing pass that follows a schedule.upsert.
func (r *Repo) ListSchedulesNeedingInit(ctx context.Context, limit int) ([]domain.Schedule, error) {
	rows, err := r.q.ListSchedulesNeedingInit(ctx, orgsqlc.ListSchedulesNeedingInitParams{OrgID: r.orgID, Limit: int64(limit)})
	if err != nil {
		return nil, err
	}
	return mapRows(rows, toDomainSchedule)
}

// AdvanceScheduleNextRunAt CASes next_run_at from its previous value (nil
// for the never-seeded case) to next. Returns rows affected - 0 means a
// concurrent cycle already advanced this tick and the caller must not fire it
// again.
func (r *Repo) AdvanceScheduleNextRunAt(ctx context.Context, id string, from *time.Time, next time.Time, updatedAt time.Time) (int64, error) {
	ms := timeToEpochMS(next)
	return r.q.AdvanceScheduleNextRunAt(ctx, orgsqlc.AdvanceScheduleNextRunAtParams{
		OrgID:       r.orgID,
		NextRunAt:   &ms,
		UpdatedAt:   timeToEpochMS(updatedAt),
		ID:          id,
		NextRunAt_2: nullableTimeToEpochMS(from),
	})
}

// NextRunByTask returns the soonest enabled, scheduled next_run_at of each of
// taskIDs
// with that schedule's cron, keyed by task id. Tasks with no enabled schedule
// are absent from the map.
func (r *Repo) NextRunByTask(ctx context.Context, taskIDs []string) (map[string]domain.TaskNextRun, error) {
	idsJSON, err := json.Marshal(taskIDs)
	if err != nil {
		return nil, err
	}
	rows, err := r.q.ListNextRunByTask(ctx, orgsqlc.ListNextRunByTaskParams{OrgID: r.orgID, IdsJson: string(idsJSON)})
	if err != nil {
		return nil, err
	}
	out := make(map[string]domain.TaskNextRun, len(rows))
	for _, row := range rows {
		out[row.TaskID] = domain.TaskNextRun{At: epochMSToTime(row.NextRunAt), Cron: row.Cron, Timezone: row.Timezone}
	}
	return out, nil
}

func toDomainSchedule(row orgsqlc.Schedule) (domain.Schedule, error) {
	inputValues, err := jsonStringToMap(row.InputValues)
	if err != nil {
		return domain.Schedule{}, fmt.Errorf("decode input_values: %w", err)
	}
	return domain.Schedule{
		ID:          row.ID,
		TaskID:      row.TaskID,
		Cron:        row.Cron,
		Timezone:    row.Timezone,
		Enabled:     int64ToBool(row.Enabled),
		InputValues: domain.InputValues(inputValues),
		FromSDK:     int64ToBool(row.FromSdk),
		NextRunAt:   nullableEpochMS(row.NextRunAt),
		UpdatedAt:   epochMSToTime(row.UpdatedAt),
	}, nil
}
