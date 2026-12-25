-- name: InsertTask :one
INSERT INTO tasks (
    org_id, id, runner_id, name, task_group, description, distribution,
    concurrency_limit, concurrency_behavior,
    max_queue_size, restart_policy, retry_delay, retry_backoff, max_retries,
    timeout, graceful_stop, log_max_size, log_on_full, log_storage, env,
    catch_up, max_catch_up_runs, jitter,
    kind, instances, autostart, restart_delay, restart_backoff, backoff_reset_after, desired_state,
    overridden_fields, failures,
    priority, script, resolved_script, sync, enabled, deleted_at, toml_snapshot,
    input_definition, input_values, retention_runs, retention_interval, updated_at, compose_service,
    manual_trigger, secrets, toml_secret_names, warn_after
) VALUES (
    $1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18, $19, $20, $21, $22, $23, $24, $25, $26, $27, $28, $29, $30, $31, $32, $33, $34, $35, $36, $37, $38, $39, $40, $41, $42, $43, $44, $45, $46, $47, $48, $49
)
RETURNING sqlc.embed(tasks), task_display_name(org_id, runner_id, id, name, compose_service)::text AS display_name;

-- name: GetTaskByID :one
SELECT sqlc.embed(tasks), task_display_name(org_id, runner_id, id, name, compose_service)::text AS display_name
FROM tasks WHERE org_id = $1 AND id = $2;

-- name: GetTaskByRunnerName :one
SELECT * FROM tasks WHERE org_id = $1 AND runner_id = $2 AND name = $3;

-- name: ListTaskRefsByIDs :many
-- Runner and display name of each listed task (ids_json is a JSON array of
-- task IDs), to label references to them, such as trigger targets.
SELECT id, runner_id, task_display_name(org_id, runner_id, id, name, compose_service)::text AS display_name FROM tasks
WHERE org_id = sqlc.arg(org_id)::text
  AND id IN (SELECT jsonb_array_elements_text(sqlc.arg(ids_json)::text::jsonb));

-- name: ListTasksByName :many
-- The live copies of one task on every runner, by runner (served by
-- idx_tasks_list_name).
SELECT sqlc.embed(tasks), task_display_name(org_id, runner_id, id, name, compose_service)::text AS display_name
FROM tasks WHERE org_id = $1 AND name = $2 AND deleted_at IS NULL ORDER BY runner_id;

-- name: ListTasksByRunnerID :many
SELECT * FROM tasks WHERE org_id = $1 AND runner_id = $2 ORDER BY updated_at DESC, id ASC;

-- name: CountTasks :one
SELECT count(*) FROM tasks WHERE org_id = $1;

-- name: UpdateTask :one
UPDATE tasks
SET name                 = $1,
    task_group           = $2,
    description          = $3,
    distribution         = $4,
    concurrency_limit    = $5,
    concurrency_behavior = $6,
    max_queue_size       = $7,
    restart_policy       = $8,
    retry_delay          = $9,
    retry_backoff        = $10,
    max_retries          = $11,
    timeout              = $12,
    graceful_stop        = $13,
    log_max_size         = $14,
    log_on_full          = $15,
    log_storage          = $16,
    env                  = $17,
    catch_up             = $18,
    max_catch_up_runs    = $19,
    jitter               = $20,
    kind                 = $21,
    instances            = $22,
    autostart            = $23,
    restart_delay        = $24,
    restart_backoff      = $25,
    backoff_reset_after  = $26,
    desired_state        = $27,
    overridden_fields    = $28,
    failures             = $29,
    priority             = $30,
    script               = $31,
    resolved_script      = $32,
    sync                 = $33,
    enabled              = $34,
    deleted_at           = $35,
    toml_snapshot        = $36,
    input_definition     = $37,
    input_values         = $38,
    retention_runs       = $39,
    retention_interval   = $40,
    updated_at           = $41,
    compose_service      = $44,
    manual_trigger       = $45,
    secrets              = $46,
    toml_secret_names    = $47,
    warn_after           = $48
WHERE org_id = $43 AND id = $42
RETURNING sqlc.embed(tasks), task_display_name(org_id, runner_id, id, name, compose_service)::text AS display_name;

-- name: SetTaskDesiredState :exec
-- Focused single-column write for ControlService start/stop/restart. Avoids a
-- full-task rewrite so a concurrent config edit is never clobbered, and leaves
-- updated_at untouched (a control action is not a config change).
-- restart_requested_at is set by a restart only.
UPDATE tasks SET desired_state = $1, restart_requested_at = $4 WHERE org_id = $2 AND id = $3;

-- name: MissedServiceRestarts :many
-- The runner's services restarted while the daemon behind this connection was
-- away: after the same install's previous connection closed and before this
-- one opened. An install's first connection missed nothing.
SELECT t.id FROM runner_connections c
JOIN tasks t ON t.org_id = c.org_id AND t.runner_id = c.runner_id
WHERE c.org_id = sqlc.arg(org_id) AND c.id = sqlc.arg(connection_id)
  AND t.restart_requested_at <= c.connected_at
  AND t.restart_requested_at >= (
      SELECT p.disconnected_at FROM runner_connections p
      WHERE p.org_id = c.org_id AND p.runner_id = c.runner_id AND p.id <> c.id
        AND p.fingerprint IS NOT DISTINCT FROM c.fingerprint
        AND p.connected_at <= c.connected_at
      ORDER BY p.connected_at DESC, p.id DESC LIMIT 1);

-- name: DeleteTask :exec
DELETE FROM tasks WHERE org_id = $1 AND id = $2;

-- name: ListExpiredTrashedTasks :many
-- The trash sweep for tasks a runner's runwisp.toml dropped: the oldest ones
-- whose grace has lapsed. The caller deletes their runs' archives, then the
-- rows (HardDeleteTrashedTasks), so a failed archive delete is retried.
SELECT id FROM tasks
WHERE org_id = sqlc.arg(org_id)::text AND deleted_at IS NOT NULL AND deleted_at < sqlc.arg(cutoff)::bigint
ORDER BY deleted_at ASC LIMIT sqlc.arg('limit')::bigint;

-- name: ListLogPathsByTaskIDs :many
-- Archives of the given tasks' runs. ids_json is a JSON array of task IDs.
SELECT log_path::text FROM executions
WHERE org_id = sqlc.arg(org_id)::text
  AND task_id IN (SELECT jsonb_array_elements_text(sqlc.arg(ids_json)::text::jsonb))
  AND log_path IS NOT NULL;

-- name: HardDeleteTrashedTasks :execrows
-- Re-checks the cutoff so a task the TOML revived meanwhile survives. FK
-- cascades drop schedules, triggers and runs.
DELETE FROM tasks
WHERE org_id = sqlc.arg(org_id)::text
  AND id IN (SELECT jsonb_array_elements_text(sqlc.arg(ids_json)::text::jsonb))
  AND deleted_at IS NOT NULL AND deleted_at < sqlc.arg(cutoff)::bigint;
