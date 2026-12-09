-- name: InsertAuditEvent :exec
INSERT INTO audit_events (
    org_id, id, at, actor_user_id, actor_kind, action, target_kind, target_id,
    target_name, details, actor_ip
) VALUES (
    $1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11
);

-- name: DeleteAuditEventsBefore :exec
-- Audit retention: runs after each new event, so it seeks the org's oldest
-- rows on idx_audit_events_at and usually finds nothing to delete.
DELETE FROM audit_events WHERE org_id = $1 AND at < $2;

-- name: ListAuditEvents :many
-- Newest first. before is the last id of the previous page (ids are ULIDs, so
-- id order is time order); an empty filter argument matches everything.
-- target_ids_json is a JSON array of target IDs, any of which matches.
SELECT * FROM audit_events
WHERE org_id = sqlc.arg(org_id)
  AND (sqlc.arg(before)::text = '' OR id < sqlc.arg(before)::text)
  AND (sqlc.arg(actor_user_id)::text = '' OR actor_user_id = sqlc.arg(actor_user_id)::text)
  AND (sqlc.arg(action_prefix)::text = '' OR starts_with(action, sqlc.arg(action_prefix)::text))
  AND (sqlc.arg(target_kind)::text = '' OR target_kind = sqlc.arg(target_kind)::text)
  AND (jsonb_array_length(sqlc.arg(target_ids_json)::text::jsonb) = 0
       OR target_id IN (SELECT jsonb_array_elements_text(sqlc.arg(target_ids_json)::text::jsonb)))
ORDER BY id DESC
LIMIT sqlc.arg('limit')::bigint;
