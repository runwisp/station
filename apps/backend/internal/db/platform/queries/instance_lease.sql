-- name: RenewInstanceLease :execrows
-- Renews the lease for its holder, or takes it over once expired. Affects no
-- row while another holder's lease is live, or when no lease exists yet.
UPDATE instance_lease SET holder = sqlc.arg(holder), expires_at = sqlc.arg(expires_at)
WHERE singleton = 1 AND (holder = sqlc.arg(holder) OR expires_at < sqlc.arg(now));

-- name: InsertInstanceLease :execrows
-- Takes the lease when no station has held it yet.
INSERT INTO instance_lease (singleton, holder, expires_at) VALUES (1, $1, $2)
ON CONFLICT (singleton) DO NOTHING;

-- name: GetInstanceLease :one
SELECT holder, expires_at FROM instance_lease WHERE singleton = 1;

-- name: ReleaseInstanceLease :exec
DELETE FROM instance_lease WHERE holder = $1;
