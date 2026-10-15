-- name: GetOrgLogStorage :one
-- No row (sql.ErrNoRows) and NULL both mean "use the deployment default".
SELECT log_storage FROM org_settings WHERE org_id = $1;

-- name: SetOrgLogStorage :exec
-- NULL resets to the deployment default.
INSERT INTO org_settings (org_id, log_storage) VALUES ($1, $2)
ON CONFLICT (org_id) DO UPDATE SET log_storage = excluded.log_storage;

-- name: GetOrgRetention :one
-- No row (sql.ErrNoRows) and NULL both mean "use the station default".
SELECT retention_runs, audit_retention_days FROM org_settings WHERE org_id = $1;

-- name: SetOrgRetention :exec
-- NULL resets a knob to the station default.
INSERT INTO org_settings (org_id, retention_runs, audit_retention_days) VALUES ($1, $2, $3)
ON CONFLICT (org_id) DO UPDATE SET
    retention_runs = excluded.retention_runs,
    audit_retention_days = excluded.audit_retention_days;
