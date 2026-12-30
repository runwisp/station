-- Task history: one row per saved change to a task's definition, holding the
-- version it replaced, so the change can be shown and undone.
--
--   id             a ULID the copies of one task share when one save changed
--                  them on several runners.
--   action         update, reset (overrides back to runwisp.toml), restore, or
--                  adopt (a runwisp.toml task took the Station task over).
--   fields         JSON array of the changed fields' REST names.
--   secrets_set,   JSON arrays of secret names. No column holds a secret's
--   secrets_removed  value, sealed or not.
--   restored_from  a restore's: the change whose old version it brought back.
--   before, after  the version as JSON (taskmgmt's taskVersion); after holds
--                  only the changed fields. TEXT, as JSONB refuses \u0000.
--
-- Who made a change is not here: that is the audit log's (its events name the
-- change as changeId).
--
-- The API prunes on insert and scrubs a value here once it becomes a secret.
-- +goose Up
CREATE TABLE task_changes (
    org_id          TEXT NOT NULL,
    task_id         TEXT NOT NULL,
    id              TEXT NOT NULL,
    at              BIGINT NOT NULL,
    action          TEXT NOT NULL,
    fields          TEXT NOT NULL,
    secrets_set     TEXT NOT NULL,
    secrets_removed TEXT NOT NULL,
    restored_from   TEXT,
    before          TEXT NOT NULL,
    after           TEXT NOT NULL,
    PRIMARY KEY (org_id, task_id, id),
    FOREIGN KEY (org_id, task_id) REFERENCES tasks (org_id, id) ON DELETE CASCADE
);

-- +goose Down
DROP TABLE task_changes;
