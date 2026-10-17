-- name: SoftDeleteExecution :execrows
-- Marks one terminal execution as soft-deleted (hidden from history lists).
-- Only an undeleted terminal row is affected; a running/pending or
-- already-deleted row returns 0 so the bulk caller reports it as skipped.
UPDATE executions
SET deleted_at = $1,
    updated_at = $2
WHERE org_id = $4 AND id = $3
  AND deleted_at IS NULL
  AND status NOT IN ('pending', 'dispatched', 'running', 'stopping');

-- name: RestoreExecution :execrows
-- Clears the soft-delete flag. Affects only a currently-deleted row.
UPDATE executions
SET deleted_at = NULL,
    updated_at = $1
WHERE org_id = $3 AND id = $2
  AND deleted_at IS NOT NULL;

-- name: SetExecutionStoppedBy :execrows
-- Records who asked to stop an active execution (or one ended on a
-- disconnect, which its runner may still be running). Written by the stop request
-- itself, next to the stop intent the scheduler acts on; the first stop
-- request wins.
UPDATE executions
SET stopped_by_user_id = $1
WHERE org_id = $3 AND id = $2
  AND stopped_by_user_id IS NULL
  AND (status IN ('pending', 'dispatched', 'running', 'stopping')
    OR (status = 'crashed' AND end_reason = 'connection-lost'));
