-- name: InsertSchedule :one
INSERT INTO schedules (
    org_id, id, task_id, cron, timezone, enabled, input_values, from_sdk, next_run_at, updated_at
) VALUES (
    $1, $2, $3, $4, $5, $6, $7, $8, $9, $10
)
RETURNING *;

-- name: ListSchedulesByTaskID :many
SELECT * FROM schedules
WHERE org_id = $1 AND task_id = $2
ORDER BY id ASC;

-- name: UpdateSchedule :one
-- In-place edit of a kept schedule (same cron + timezone). The caller resets
-- next_run_at to NULL when enabled flips so the worker re-seeds the clock.
UPDATE schedules
SET enabled = $1, input_values = $2, next_run_at = $3, updated_at = $4, from_sdk = $7
WHERE org_id = $6 AND id = $5
RETURNING *;

-- name: DetachExecutionsFromSchedule :exec
-- executions.schedule_id is ON DELETE CASCADE, so deleting a schedule would
-- wipe every run it ever fired. Detach the history first. schedule_id has no
-- index: this scans the org's executions, which is acceptable because it only runs when
-- an operator or a TOML edit really removes a schedule.
UPDATE executions SET schedule_id = NULL WHERE org_id = $1 AND schedule_id = $2;

-- name: DeleteScheduleByID :exec
DELETE FROM schedules WHERE org_id = $1 AND id = $2;

-- name: ListDueSchedules :many
SELECT * FROM schedules
WHERE org_id = sqlc.arg(org_id)
  AND enabled = 1
  AND next_run_at IS NOT NULL
  AND next_run_at <= sqlc.narg(next_run_at)
ORDER BY next_run_at ASC, id ASC
LIMIT sqlc.arg('limit')::bigint;

-- name: ListSchedulesNeedingInit :many
-- Enabled schedules that have never had their first fire-time computed
-- (next_run_at IS NULL). The worker seeds these on the first processing pass
-- after a schedule.upsert so the cron clock starts without firing immediately.
SELECT * FROM schedules
WHERE org_id = sqlc.arg(org_id) AND enabled = 1 AND next_run_at IS NULL
ORDER BY id ASC
LIMIT sqlc.arg('limit')::bigint;

-- name: AdvanceScheduleNextRunAt :execrows
-- CAS guard on the previous next_run_at (IS NOT DISTINCT FROM handles the
-- NULL seed case):
-- two cycles racing the same due tick advance it exactly once, so a tick can
-- never be double-fired or skipped by a concurrent double-advance.
UPDATE schedules
SET next_run_at = $1, updated_at = $2
WHERE org_id = $5 AND id = $3 AND next_run_at IS NOT DISTINCT FROM $4;

-- name: ListNextRunByTask :many
-- Soonest enabled, scheduled next_run_at of each listed task (a task-list
-- page; ids_json is a JSON array of task IDs), with the cron and timezone of
-- that soonest schedule. Ties go to the lowest schedule id. A disabled or
-- trashed task never fires, so it has no next run.
SELECT DISTINCT ON (s.task_id) s.task_id, s.next_run_at::bigint AS next_run_at, s.cron, s.timezone
FROM schedules AS s
JOIN tasks AS t ON t.org_id = s.org_id AND t.id = s.task_id
WHERE s.org_id = sqlc.arg(org_id)::text
  AND s.task_id IN (SELECT jsonb_array_elements_text(sqlc.arg(ids_json)::text::jsonb))
  AND s.enabled = 1 AND s.next_run_at IS NOT NULL
  AND t.enabled = 1 AND t.deleted_at IS NULL
ORDER BY s.task_id, s.next_run_at, s.id;
