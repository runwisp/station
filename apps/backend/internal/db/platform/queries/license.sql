-- name: UpsertLicenseSample :exec
-- A second sample in the same hour (a restart) keeps the larger count.
INSERT INTO license_samples (hour, machines) VALUES ($1, $2)
ON CONFLICT (hour) DO UPDATE SET machines = GREATEST(license_samples.machines, EXCLUDED.machines);

-- name: DeleteLicenseSamplesBefore :exec
DELETE FROM license_samples WHERE hour < $1;

-- name: ListLicenseSamplesSince :many
SELECT machines FROM license_samples WHERE hour >= $1;

-- name: GetLicenseLease :one
SELECT license_key, license_lease, license_renewed_at, license_error FROM installation WHERE singleton = 1;

-- name: SetLicenseLease :exec
INSERT INTO installation (singleton, id, license_key, license_lease, license_renewed_at, license_error) VALUES (1, $1, $2, $3, $4, $5)
ON CONFLICT (singleton) DO UPDATE SET license_key = EXCLUDED.license_key, license_lease = EXCLUDED.license_lease,
    license_renewed_at = EXCLUDED.license_renewed_at, license_error = EXCLUDED.license_error;
