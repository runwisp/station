-- name: RenewInstanceLease :one
-- Renews the lease for its holder, or takes it over once expired. Returns no
-- row while another holder's lease is live, or when no lease exists yet.
-- Renewals further apart than min_gap mean the station was down in between:
-- that time is kept as the last downtime.
UPDATE instance_lease SET holder = sqlc.arg(holder), expires_at = sqlc.arg(expires_at),
    seen_at = sqlc.arg(now)::bigint,
    down_from = CASE WHEN sqlc.arg(now)::bigint - seen_at > sqlc.arg(min_gap)::bigint THEN seen_at ELSE down_from END,
    down_until = CASE WHEN sqlc.arg(now)::bigint - seen_at > sqlc.arg(min_gap)::bigint THEN sqlc.arg(now)::bigint ELSE down_until END
WHERE singleton = 1 AND (holder = sqlc.arg(holder) OR expires_at < sqlc.arg(now)::bigint)
RETURNING down_from, down_until;

-- name: InsertInstanceLease :execrows
-- Takes the lease when no station has held it yet.
INSERT INTO instance_lease (singleton, holder, expires_at, seen_at) VALUES (1, $1, $2, $3)
ON CONFLICT (singleton) DO NOTHING;

-- name: GetInstanceLease :one
SELECT holder, expires_at FROM instance_lease WHERE singleton = 1;

-- name: ReleaseInstanceLease :exec
-- Frees the lease at once. The row stays, so the next station can tell since
-- when none was running.
UPDATE instance_lease SET expires_at = 0, seen_at = sqlc.arg(now)::bigint
WHERE holder = sqlc.arg(holder);
