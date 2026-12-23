-- A sync now clears a field whose key is not in the TOML, unless it is in
-- overridden_fields. Until now it kept the field's value, and a Station edit
-- of such a field was not recorded as an override: record those edits, so the
-- next sync keeps them. A value the TOML once set and dropped looks the same
-- and is recorded too; resetting the override clears it. Parameters
-- (input_definition) are left out: the dashboard can't edit them, so a leftover
-- there comes from the TOML.
-- +goose Up
UPDATE tasks t
SET overridden_fields = (COALESCE(t.overridden_fields, '[]')::jsonb || u.keys)::text
FROM (
    SELECT s.org_id, s.id, jsonb_agg(f.key ORDER BY f.key) AS keys
    FROM tasks s
    CROSS JOIN LATERAL (VALUES
        ('catchUp', s.catch_up IS NOT NULL AND COALESCE(s.toml_snapshot::jsonb ->> 'CatchUp', '') = ''),
        ('inputValues', s.input_values NOT IN ('{}', 'null') AND s.toml_snapshot::jsonb ->> 'InputValues' IS NULL),
        ('jitter', s.jitter IS NOT NULL AND s.toml_snapshot::jsonb ->> 'Jitter' IS NULL),
        ('logMaxSize', s.log_max_size IS NOT NULL AND s.toml_snapshot::jsonb ->> 'LogMaxSize' IS NULL),
        ('maxCatchUpRuns', s.max_catch_up_runs IS NOT NULL AND s.toml_snapshot::jsonb ->> 'MaxCatchUpRuns' IS NULL),
        ('priority', s.priority <> 0 AND s.toml_snapshot::jsonb ->> 'Priority' IS NULL)
    ) AS f (key, unrecorded)
    WHERE s.sync IS NOT NULL AND s.toml_snapshot IS NOT NULL AND f.unrecorded
      AND NOT COALESCE(s.overridden_fields, '[]')::jsonb @> to_jsonb(f.key)
    GROUP BY s.org_id, s.id
) AS u
WHERE t.org_id = u.org_id AND t.id = u.id;

-- +goose Down
SELECT 1;
