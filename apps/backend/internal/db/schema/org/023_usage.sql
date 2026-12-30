-- CPU and memory use.
--
-- execution_usage: a run's own history as the daemon protocol's usage chunks
-- (internal/usage/chunk.go), only of runs that failed or somebody looked at. It
-- goes with the run.
-- usage_minutes: what one daemon reported, minute by minute (a usage.Block of
-- up to 10 minutes), for two days. Never updated.
-- usage_totals: the same added up, kept 13 months. bucket_hours 1: a row per
-- UTC day with its hours. bucket_hours 24: a row per UTC month with its days.
-- usage_daemons: one row per daemon install that reported. The minutes that
-- start before rolled_until are in usage_totals.

-- +goose Up
ALTER TABLE executions ADD COLUMN memory_kib_seconds BIGINT;

CREATE TABLE execution_usage (
    org_id       TEXT NOT NULL,
    execution_id TEXT NOT NULL,
    chunk        BIGINT NOT NULL,
    start_at     BIGINT NOT NULL,
    data         BYTEA NOT NULL,
    PRIMARY KEY (org_id, execution_id, chunk),
    FOREIGN KEY (org_id, execution_id) REFERENCES executions (org_id, id) ON DELETE CASCADE
);

CREATE TABLE usage_daemons (
    org_id       TEXT NOT NULL,
    runner_id    TEXT NOT NULL,
    fingerprint  TEXT NOT NULL,
    rolled_until BIGINT NOT NULL,
    PRIMARY KEY (org_id, runner_id, fingerprint),
    FOREIGN KEY (org_id, runner_id) REFERENCES runners (org_id, id) ON DELETE CASCADE
);

CREATE TABLE usage_minutes (
    org_id      TEXT NOT NULL,
    runner_id   TEXT NOT NULL,
    fingerprint TEXT NOT NULL,
    start_at    BIGINT NOT NULL,
    data        BYTEA NOT NULL,
    PRIMARY KEY (org_id, runner_id, fingerprint, start_at),
    FOREIGN KEY (org_id, runner_id, fingerprint)
        REFERENCES usage_daemons (org_id, runner_id, fingerprint) ON DELETE CASCADE
);

CREATE TABLE usage_totals (
    org_id       TEXT NOT NULL,
    runner_id    TEXT NOT NULL,
    fingerprint  TEXT NOT NULL,
    bucket_hours BIGINT NOT NULL,
    start_at     BIGINT NOT NULL,
    data         BYTEA NOT NULL,
    PRIMARY KEY (org_id, runner_id, fingerprint, bucket_hours, start_at),
    FOREIGN KEY (org_id, runner_id, fingerprint)
        REFERENCES usage_daemons (org_id, runner_id, fingerprint) ON DELETE CASCADE
);

-- data is compressed already.
ALTER TABLE usage_minutes ALTER COLUMN data SET STORAGE EXTERNAL;
ALTER TABLE usage_totals ALTER COLUMN data SET STORAGE EXTERNAL;

-- +goose Down
DROP TABLE usage_totals;
DROP TABLE usage_minutes;
DROP TABLE usage_daemons;
DROP TABLE execution_usage;
ALTER TABLE executions DROP COLUMN memory_kib_seconds;
