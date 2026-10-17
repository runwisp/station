-- name: InsertMember :one
INSERT INTO members (
    id, org_id, user_id, invited_email, invited_name, roles, permissions, status, updated_at, invited_by
) VALUES (
    $1, $2, $3, $4, $5, $6, $7, $8, $9, $10
)
RETURNING *;

-- name: ListMembersByUser :many
SELECT * FROM members WHERE user_id = $1 ORDER BY org_id;

-- name: CountOwners :one
-- Active members holding `*` directly or through one of owner_roles (the
-- org's roles granting `*`, as a JSON array), counted up to limit: the owner checks only ask
-- for none, one or more, so the scan stops at the second owner.
SELECT count(*)::bigint FROM (
    SELECT 1 FROM members
    WHERE org_id = sqlc.arg(org_id)::text
      AND status = 'active'
      AND (permissions::jsonb ? '*' OR roles::jsonb ?| ARRAY(SELECT jsonb_array_elements_text(sqlc.arg(owner_roles_json)::text::jsonb)))
    LIMIT sqlc.arg('limit')::bigint
) AS owners;

-- name: CountOwnedOrgs :one
-- The orgs where user_id is an active member holding `*`, directly or through
-- one of the org's roles, counted up to limit.
SELECT count(*)::bigint FROM (
    SELECT 1 FROM members m
    WHERE m.user_id = sqlc.arg(user_id)::text
      AND m.status = 'active'
      AND (m.permissions::jsonb ? '*' OR EXISTS (
          SELECT 1 FROM roles r
          WHERE r.org_id = m.org_id AND r.permissions::jsonb ? '*' AND m.roles::jsonb ? r.id
      ))
    LIMIT sqlc.arg('limit')::bigint
) AS owned;

-- name: CountActiveMembers :one
-- The org's active members, counted up to limit.
SELECT count(*)::bigint FROM (
    SELECT 1 FROM members
    WHERE org_id = sqlc.arg(org_id)::text AND status = 'active'
    LIMIT sqlc.arg('limit')::bigint
) AS active;

-- name: ListInvitesSentBy :many
-- The org's pending invites the user sent.
SELECT * FROM members
WHERE org_id = sqlc.arg(org_id)::text AND status = 'invited'
  AND invited_by = sqlc.arg(user_id)::text
ORDER BY id;

-- name: ListMembersWithRole :many
-- The org's members holding role, pending invites included.
SELECT * FROM members
WHERE org_id = sqlc.arg(org_id)::text AND roles::jsonb ? sqlc.arg(role)::text
ORDER BY id;

-- name: RoleHolderCounts :many
-- How many members (and how many of them pending invites) hold each of
-- role_ids_json (a JSON array of role ids). Roles nobody holds are absent.
SELECT r.role_id::text AS role_id,
    count(*)::bigint AS members,
    (count(*) FILTER (WHERE m.status = 'invited'))::bigint AS invited
FROM members m
CROSS JOIN LATERAL jsonb_array_elements_text(m.roles::jsonb) AS r(role_id)
WHERE m.org_id = sqlc.arg(org_id)::text
  AND r.role_id IN (SELECT jsonb_array_elements_text(sqlc.arg(role_ids_json)::text::jsonb))
GROUP BY r.role_id;

-- name: GetMemberByID :one
SELECT * FROM members WHERE id = $1;

-- name: GetMemberByOrgUser :one
SELECT * FROM members WHERE org_id = $1 AND user_id = $2 LIMIT 1;

-- name: GetMemberByOrgEmail :one
SELECT * FROM members WHERE org_id = $1 AND invited_email = $2 LIMIT 1;

-- name: UpdateMember :one
UPDATE members SET
    user_id = $1,
    invited_email = $2,
    invited_name = $3,
    roles = $4,
    permissions = $5,
    status = $6,
    updated_at = $7
WHERE id = $8
RETURNING *;

-- name: DeleteMember :exec
DELETE FROM members WHERE id = $1;

-- name: ListMyInvitePage :many
-- One page, in id order on members_invited_email_id_idx, of the pending
-- invites addressed to email whose org is active and whose invite link is
-- still live at now. The identifier is magiclink.OrgInviteIdentifier
-- (invite:<org id>:<email>); keep the two in step.
SELECT m.id, m.org_id, o.name AS org_name, v.expires_at::bigint AS expires_at
FROM members m
JOIN organizations o ON o.id = m.org_id AND o.status = 'active'
CROSS JOIN LATERAL (
    SELECT max(expires_at) AS expires_at FROM verifications
    WHERE identifier = 'invite:' || m.org_id || ':' || sqlc.arg(email)::text
      AND expires_at > sqlc.arg(now)::bigint
) AS v
WHERE m.status = 'invited' AND m.invited_email = sqlc.arg(email)::text
  AND m.id > sqlc.arg(after)::text
  AND v.expires_at IS NOT NULL
ORDER BY m.id
LIMIT sqlc.arg('limit')::bigint;

-- name: CountMyInvites :one
-- Invites as in ListMyInvitePage, counted up to limit.
SELECT count(*)::bigint FROM (
    SELECT 1 FROM members m
    JOIN organizations o ON o.id = m.org_id AND o.status = 'active'
    WHERE m.status = 'invited' AND m.invited_email = sqlc.arg(email)::text
      AND EXISTS (
        SELECT 1 FROM verifications
        WHERE identifier = 'invite:' || m.org_id || ':' || sqlc.arg(email)::text
          AND expires_at > sqlc.arg(now)::bigint)
    LIMIT sqlc.arg('limit')::bigint
) AS matched;

-- name: DeleteMembersByOrg :exec
DELETE FROM members WHERE org_id = $1;

-- name: IsVerifiedMemberEmail :one
-- Whether email is the verified address of an active member of the org.
SELECT EXISTS (
    SELECT 1 FROM members m JOIN users u ON u.id = m.user_id
    WHERE m.org_id = $1 AND m.status = 'active'
      AND u.email = $2 AND u.email_verified_at IS NOT NULL
);

-- name: ListMemberPage :many
-- One page of the org's members in id (join) order on members_org_id_id_idx,
-- with the linked user: after is the last id of the previous page ('' on the
-- first), q a lower-case substring of the user's name or email or the
-- invited name or email ('' for any), role a role id the member holds ('' for
-- any).
SELECT sqlc.embed(m), u.name AS user_name, u.email AS user_email, u.image AS user_image
FROM members m
LEFT JOIN users u ON u.id = m.user_id
WHERE m.org_id = sqlc.arg(org_id)::text
  AND m.id > sqlc.arg(after)::text
  AND (sqlc.arg(q)::text = ''
    OR strpos(lower(COALESCE(u.name, '')), sqlc.arg(q)::text) > 0
    OR strpos(lower(COALESCE(u.email, '')), sqlc.arg(q)::text) > 0
    OR strpos(lower(COALESCE(m.invited_name, '')), sqlc.arg(q)::text) > 0
    OR strpos(lower(COALESCE(m.invited_email, '')), sqlc.arg(q)::text) > 0)
  AND (sqlc.arg(role)::text = '' OR m.roles::jsonb ? sqlc.arg(role)::text)
ORDER BY m.id
LIMIT sqlc.arg('limit')::bigint;

-- name: CountMembers :one
-- Members matching q and role (as in ListMemberPage), counted up to limit.
SELECT count(*)::bigint FROM (
    SELECT 1 FROM members m
    LEFT JOIN users u ON u.id = m.user_id
    WHERE m.org_id = sqlc.arg(org_id)::text
      AND (sqlc.arg(q)::text = ''
        OR strpos(lower(COALESCE(u.name, '')), sqlc.arg(q)::text) > 0
        OR strpos(lower(COALESCE(u.email, '')), sqlc.arg(q)::text) > 0
        OR strpos(lower(COALESCE(m.invited_name, '')), sqlc.arg(q)::text) > 0
        OR strpos(lower(COALESCE(m.invited_email, '')), sqlc.arg(q)::text) > 0)
      AND (sqlc.arg(role)::text = '' OR m.roles::jsonb ? sqlc.arg(role)::text)
    LIMIT sqlc.arg('limit')::bigint
) AS matched;
