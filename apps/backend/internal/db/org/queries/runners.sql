-- name: InsertRunner :one
-- The type column (host/cluster) is no longer used and keeps its default;
-- it stays so a station mid-upgrade that still reads it keeps working.
-- A new runner starts with its notifications on, whatever a deleted runner of
-- the same name had.
WITH unmuted AS (
    DELETE FROM notification_mutes
    WHERE notification_mutes.org_id = sqlc.arg(org_id) AND target_kind = 'runner' AND target_id = sqlc.arg(id)
)
INSERT INTO runners (
    org_id, id, enabled, concurrency_limit, task_names, updated_at
) VALUES (
    sqlc.arg(org_id), sqlc.arg(id), sqlc.arg(enabled), sqlc.narg(concurrency_limit), sqlc.arg(task_names), sqlc.arg(updated_at)
)
RETURNING *;

-- name: GetRunnerByID :one
-- last_capabilities is what the runner's newest connection advertised (empty if it
-- never connected); it tells whether the daemon accepts Station dispatch.
-- last_seen_at is when that connection closed (when it opened, if it is still
-- open); 0 if the runner never connected. last_close_reason is why it
-- closed ('' while open or unknown).
SELECT sqlc.embed(runners),
    COALESCE((
        SELECT c.capabilities FROM runner_connections c
        WHERE c.org_id = runners.org_id AND c.runner_id = runners.id
        ORDER BY c.connected_at DESC LIMIT 1
    ), '')::text AS last_capabilities,
    COALESCE((
        SELECT COALESCE(c.disconnected_at, c.connected_at) FROM runner_connections c
        WHERE c.org_id = runners.org_id AND c.runner_id = runners.id
        ORDER BY c.connected_at DESC LIMIT 1
    ), 0)::bigint AS last_seen_at,
    COALESCE((
        SELECT c.close_reason FROM runner_connections c
        WHERE c.org_id = runners.org_id AND c.runner_id = runners.id
        ORDER BY c.connected_at DESC LIMIT 1
    ), '')::text AS last_close_reason
FROM runners WHERE runners.org_id = $1 AND runners.id = $2;

-- name: ListRunnerPage :many
-- One page of the runner list in id order, on the primary key: after is the
-- last id of the previous page ('' on the first), q a lower-case substring of
-- the id ('' for any), status one of online, offline, disabled ('' for any).
-- online_json is a JSON array of the org's runners with a live connection
-- (the live registry knows them, the database does not). task_count counts
-- the live tasks of each row on idx_tasks_runner_id; queued_count its pending
-- runs on idx_executions_runner_pending (pending rows are never soft-deleted).
SELECT sqlc.embed(runners),
    (
        SELECT count(*) FROM tasks t
        WHERE t.org_id = runners.org_id AND t.runner_id = runners.id AND t.deleted_at IS NULL
    )::bigint AS task_count,
    (
        SELECT count(*) FROM executions e
        WHERE e.org_id = runners.org_id AND e.runner_id = runners.id AND e.status = 'pending'
    )::bigint AS queued_count,
    COALESCE((
        SELECT c.capabilities FROM runner_connections c
        WHERE c.org_id = runners.org_id AND c.runner_id = runners.id
        ORDER BY c.connected_at DESC LIMIT 1
    ), '')::text AS last_capabilities,
    COALESCE((
        SELECT COALESCE(c.disconnected_at, c.connected_at) FROM runner_connections c
        WHERE c.org_id = runners.org_id AND c.runner_id = runners.id
        ORDER BY c.connected_at DESC LIMIT 1
    ), 0)::bigint AS last_seen_at
FROM runners
WHERE runners.org_id = sqlc.arg(org_id)::text
  AND runners.id > sqlc.arg(after)::text
  AND (sqlc.arg(q)::text = '' OR strpos(lower(runners.id), sqlc.arg(q)::text) > 0)
  AND (sqlc.arg(status)::text = ''
    OR (sqlc.arg(status)::text = 'disabled' AND runners.enabled = 0)
    OR (sqlc.arg(status)::text = 'online' AND runners.enabled = 1
        AND runners.id IN (SELECT jsonb_array_elements_text(sqlc.arg(online_json)::text::jsonb)))
    OR (sqlc.arg(status)::text = 'offline' AND runners.enabled = 1
        AND runners.id NOT IN (SELECT jsonb_array_elements_text(sqlc.arg(online_json)::text::jsonb))))
ORDER BY runners.id
LIMIT sqlc.arg('limit')::bigint;

-- name: CountRunners :one
-- Runners matching q and status (as in ListRunnerPage), counted up to limit.
SELECT count(*)::bigint FROM (
    SELECT 1 FROM runners
    WHERE org_id = sqlc.arg(org_id)::text
      AND (sqlc.arg(q)::text = '' OR strpos(lower(id), sqlc.arg(q)::text) > 0)
      AND (sqlc.arg(status)::text = ''
        OR (sqlc.arg(status)::text = 'disabled' AND enabled = 0)
        OR (sqlc.arg(status)::text = 'online' AND enabled = 1
            AND id IN (SELECT jsonb_array_elements_text(sqlc.arg(online_json)::text::jsonb)))
        OR (sqlc.arg(status)::text = 'offline' AND enabled = 1
            AND id NOT IN (SELECT jsonb_array_elements_text(sqlc.arg(online_json)::text::jsonb))))
    LIMIT sqlc.arg('limit')::bigint
) AS matched;

-- name: RunnerTaskCounts :one
-- The runner's live tasks: how many, how many disabled, and how many whose
-- newest run failed. The newest run is one backwards seek per task on
-- idx_executions_task, so the read is O(the runner's tasks).
SELECT count(*)::bigint AS total,
    count(*) FILTER (WHERE t.enabled = 0)::bigint AS disabled,
    count(*) FILTER (WHERE (
        SELECT e.status FROM executions e
        WHERE e.org_id = t.org_id AND e.task_id = t.id AND e.deleted_at IS NULL
        ORDER BY e.id DESC LIMIT 1
    ) IN ('err', 'timeout', 'crashed'))::bigint AS failing,
    -- Its pending runs, on idx_executions_runner_pending (as in the runner list).
    (
        SELECT count(*) FROM executions e
        WHERE e.org_id = sqlc.arg(org_id)::text AND e.runner_id = sqlc.arg(runner_id)::text
          AND e.status = 'pending'
    )::bigint AS queued
FROM tasks t
WHERE t.org_id = sqlc.arg(org_id)::text AND t.runner_id = sqlc.arg(runner_id)::text
  AND t.deleted_at IS NULL;

-- name: UpdateRunner :one
UPDATE runners
SET enabled              = $1,
    concurrency_limit    = $2,
    task_names           = $3,
    updated_at           = $4,
    env                  = $7,
    secrets              = $8
WHERE org_id = $6 AND id = $5
RETURNING *;

-- name: SetRunnerTasksHash :exec
UPDATE runners SET tasks_hash = $3 WHERE org_id = $1 AND id = $2;

-- name: GetRunnerTasksHash :one
SELECT COALESCE(tasks_hash, '')::text FROM runners WHERE org_id = $1 AND id = $2;

-- name: DeleteRunner :exec
DELETE FROM runners WHERE org_id = $1 AND id = $2;

-- name: ListRunnerIDs :many
-- Every runner of the org, for org-wide log search to list the ones it
-- could not search.
SELECT id FROM runners WHERE org_id = $1 ORDER BY id;

-- name: CountUsage :one
SELECT
    (SELECT COUNT(*) FROM runners WHERE org_id = sqlc.arg(org_id)::text)::bigint AS runners,
    (SELECT COUNT(*) FROM tasks WHERE org_id = sqlc.arg(org_id)::text)::bigint AS tasks;
