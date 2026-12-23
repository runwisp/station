-- name: InsertOrganization :one
INSERT INTO organizations (
    id, name, status, updated_at, created_at
) VALUES (
    $1, $2, $3, $4, $4
)
RETURNING *;

-- name: ListInstanceOrganizationPage :many
-- One page of the active orgs with their active member counts, for the
-- operator, by name then id on organizations_active_name_id_idx, after
-- (after_name, after_id) ('' and '' on the first page); q is a lower-case
-- substring of the name or id ('' for any).
SELECT o.id, o.name, o.created_at,
    (SELECT count(*) FROM members m
     WHERE m.org_id = o.id AND m.status = 'active' AND m.user_id IS NOT NULL)::bigint AS member_count
FROM organizations o
WHERE o.status = 'active'
  AND (sqlc.arg(q)::text = '' OR strpos(lower(o.name), sqlc.arg(q)::text) > 0 OR strpos(o.id, sqlc.arg(q)::text) > 0)
  AND (o.name, o.id) > (sqlc.arg(after_name)::text, sqlc.arg(after_id)::text)
ORDER BY o.name, o.id
LIMIT sqlc.arg('limit')::bigint;

-- name: CountInstanceOrganizations :one
-- Orgs as in ListInstanceOrganizationPage, counted up to limit.
SELECT count(*)::bigint FROM (
    SELECT 1 FROM organizations o
    WHERE o.status = 'active'
      AND (sqlc.arg(q)::text = '' OR strpos(lower(o.name), sqlc.arg(q)::text) > 0 OR strpos(o.id, sqlc.arg(q)::text) > 0)
    LIMIT sqlc.arg('limit')::bigint
) AS matched;

-- name: GetOrganizationByID :one
SELECT * FROM organizations WHERE id = $1;

-- name: FindProvisioningOrganization :one
-- A half-provisioned org under this name the user is an active member of
-- (names are not unique; only its creator is a member while it provisions).
SELECT o.* FROM organizations o
INNER JOIN members m ON m.org_id = o.id
WHERE o.name = $1 AND m.user_id = $2 AND m.status = 'active' AND o.status = 'provisioning'
ORDER BY o.id
LIMIT 1;

-- name: UpdateOrganization :one
UPDATE organizations SET name = $1, updated_at = $2 WHERE id = $3
RETURNING *;

-- name: SetOrganizationStatus :exec
UPDATE organizations SET status = $1, updated_at = $2 WHERE id = $3;

-- name: ListUserOrgPage :many
-- One page of the orgs user_id is an active member of, by name then id,
-- after (after_name, after_id) ('' and '' on the first page); q is a
-- lower-case substring of the name ('' for any). Only active orgs: one
-- whose creation failed part-way ('provisioning') can't be opened.
-- A bounded scan of the user's memberships on members_user_id_idx.
SELECT o.* FROM members m
JOIN organizations o ON o.id = m.org_id
WHERE m.user_id = sqlc.arg(user_id)::text AND m.status = 'active'
  AND o.status = 'active'
  AND (sqlc.arg(q)::text = '' OR strpos(lower(o.name), sqlc.arg(q)::text) > 0)
  AND (o.name, o.id) > (sqlc.arg(after_name)::text, sqlc.arg(after_id)::text)
ORDER BY o.name, o.id
LIMIT sqlc.arg('limit')::bigint;

-- name: CountUserOrgs :one
-- Orgs as in ListUserOrgPage, counted up to limit.
SELECT count(*)::bigint FROM (
    SELECT 1 FROM members m
    JOIN organizations o ON o.id = m.org_id
    WHERE m.user_id = sqlc.arg(user_id)::text AND m.status = 'active'
      AND o.status = 'active'
      AND (sqlc.arg(q)::text = '' OR strpos(lower(o.name), sqlc.arg(q)::text) > 0)
    LIMIT sqlc.arg('limit')::bigint
) AS matched;

-- name: ListActiveOrganizationIDs :many
-- Only 'active' orgs are returned: a row reaches 'active' only after its
-- provisioning succeeds, so a stale 'provisioning' row (a CreateOrg that
-- failed part-way) is skipped by the scheduler wake-seeder/rebuild instead of
-- being processed before it is ready.
SELECT id FROM organizations WHERE status = 'active' ORDER BY id ASC;

-- name: ListOrganizationIDsByStatus :many
SELECT id FROM organizations WHERE status = $1 ORDER BY id ASC;
