-- name: InsertTaskTrigger :exec
INSERT INTO task_triggers (
    org_id, source_task_id, target_task_id, condition
) VALUES (
    $1, $2, $3, $4
);

-- name: ListTaskTriggersBySource :many
SELECT * FROM task_triggers
WHERE org_id = $1 AND source_task_id = $2
ORDER BY target_task_id ASC, condition ASC;

-- name: DeleteTaskTriggersBySource :exec
DELETE FROM task_triggers WHERE org_id = $1 AND source_task_id = $2;
