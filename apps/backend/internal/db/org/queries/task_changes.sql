-- name: InsertTaskChange :exec
INSERT INTO task_changes (
    org_id, task_id, id, at, action, fields,
    secrets_set, secrets_removed, restored_from, before, after
) VALUES (
    $1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11
);

-- name: PruneTaskChanges :exec
-- Runs after each insert: drops all but the task's newest keep changes.
DELETE FROM task_changes c
WHERE c.org_id = sqlc.arg(org_id) AND c.task_id = sqlc.arg(task_id)
  AND c.id <= (
      SELECT o.id FROM task_changes o
      WHERE o.org_id = sqlc.arg(org_id) AND o.task_id = sqlc.arg(task_id)
      ORDER BY o.id DESC
      OFFSET sqlc.arg(keep)::bigint LIMIT 1
  );

-- name: ListTaskChanges :many
-- The changes of some tasks (a JSON array of ids: one task's copies), newest
-- first, without their versions. The limit counts changes, not rows: one save
-- on several copies has a row on each.
SELECT c.task_id, c.id, c.at, c.action, c.fields,
       c.secrets_set, c.secrets_removed, c.restored_from
FROM task_changes c
WHERE c.org_id = sqlc.arg(org_id)
  AND c.task_id IN (SELECT jsonb_array_elements_text(sqlc.arg(task_ids_json)::text::jsonb))
  AND c.id IN (
      SELECT DISTINCT o.id FROM task_changes o
      WHERE o.org_id = sqlc.arg(org_id)
        AND o.task_id IN (SELECT jsonb_array_elements_text(sqlc.arg(task_ids_json)::text::jsonb))
      ORDER BY o.id DESC
      LIMIT sqlc.arg('limit')::bigint
  )
ORDER BY c.id DESC, c.task_id;

-- name: GetTaskChange :one
SELECT * FROM task_changes WHERE org_id = $1 AND task_id = $2 AND id = $3;

-- name: ListTaskChangeVersions :many
-- Every stored version of a task, to scrub a value that became a secret.
SELECT id, before, after FROM task_changes WHERE org_id = $1 AND task_id = $2;

-- name: UpdateTaskChangeVersions :exec
UPDATE task_changes SET before = sqlc.arg(before), after = sqlc.arg(after)
WHERE org_id = sqlc.arg(org_id) AND task_id = sqlc.arg(task_id) AND id = sqlc.arg(id);
