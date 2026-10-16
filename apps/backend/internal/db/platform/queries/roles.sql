-- name: InsertRole :one
INSERT INTO roles (id, org_id, name, description, permissions, updated_at)
VALUES ($1, $2, $3, $4, $5, $6)
RETURNING *;

-- name: GetRolesByOrgID :many
SELECT * FROM roles WHERE org_id = $1;

-- name: ListRolePage :many
-- One page of the org's roles in name order on roles_org_id_name_idx (names
-- are unique per org): after is the last name of the previous page ('' on the
-- first), q a lower-case substring of the name or description ('' for any).
SELECT * FROM roles
WHERE org_id = sqlc.arg(org_id)::text
  AND name > sqlc.arg(after)::text
  AND (sqlc.arg(q)::text = ''
    OR strpos(lower(name), sqlc.arg(q)::text) > 0
    OR strpos(lower(description), sqlc.arg(q)::text) > 0)
ORDER BY name
LIMIT sqlc.arg('limit')::bigint;

-- name: CountRoles :one
-- Roles matching q (as in ListRolePage), counted up to limit.
SELECT count(*)::bigint FROM (
    SELECT 1 FROM roles
    WHERE org_id = sqlc.arg(org_id)::text
      AND (sqlc.arg(q)::text = ''
        OR strpos(lower(name), sqlc.arg(q)::text) > 0
        OR strpos(lower(description), sqlc.arg(q)::text) > 0)
    LIMIT sqlc.arg('limit')::bigint
) AS matched;

-- name: GetRoleByID :one
SELECT * FROM roles WHERE id = $1;

-- name: GetRoleByOrgName :one
SELECT * FROM roles WHERE org_id = $1 AND name = $2 LIMIT 1;

-- name: UpdateRole :one
UPDATE roles SET name = $1, description = $2, permissions = $3, updated_at = $4
WHERE id = $5
RETURNING *;

-- name: DeleteRole :exec
DELETE FROM roles WHERE id = $1;

-- name: CountMembersWithRole :one
SELECT COUNT(*) FROM members
WHERE org_id = sqlc.arg(org_id)
  AND strpos(roles, sqlc.arg(role_token)) > 0;

-- name: DeleteRolesByOrg :exec
DELETE FROM roles WHERE org_id = $1;
