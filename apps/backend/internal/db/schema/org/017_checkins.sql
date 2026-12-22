-- Check-ins: jobs that run outside RunWisp (a crontab, a systemd timer, a
-- Kubernetes CronJob) and ping the station when they finish.
--
-- checkins: one row per name. Setting one up or its first ping creates it.
-- cron is when a ping is expected ('' = no schedule, '@every 2h0m0s' an
-- interval counted from the last ping), set from a crontab or by hand, never
-- worked out from pings. late_ms is how late a ping may be, 0 = auto.
--
-- checkin_hosts: one row per machine that pings a check-in (host '' when the
-- pings don't name one).
--   joined          it has pinged on schedule, so it is expected to. Before
--                   that its pings are tests.
--   expected_at     the next expected ping, and due_at the moment that counts
--                   as missed; both NULL while nothing is expected.
--   last_late_ms    how late the last ping came, when over what is allowed.
--   missed_at       when the first ping of the current outage was missed (NULL
--                   = not missed), last_missed_at when the latest one was.
--   alerted         a failed or missed alert of its own is out.
--   down            the machine stopped pinging: one alert covers every
--                   check-in it misses.
--   removed         no longer expected; its history stays and its next ping
--                   brings it back.
--   old_key         its last ping used the key a rotation retired.
--
-- checkin_pings: the recent pings per machine, newest kept (the API prunes
-- on insert). exit_code NULL is an expected ping that never came.
-- off_schedule: it came at no scheduled time (a test, or a run by hand).
--
-- org_settings.ping_key is the org's key for the public ping URL;
-- ping_key_old keeps working until ping_key_old_until after a rotation. Both
-- are stored readable: the dashboard shows the key again in every snippet,
-- and it can only send pings.
--
-- A notification rule still about exactly the Failures gains the check-in
-- failures and their all-clears.
-- +goose Up
CREATE TABLE checkins (
    org_id     TEXT NOT NULL,
    name       TEXT NOT NULL,
    cron       TEXT NOT NULL DEFAULT '',
    timezone   TEXT NOT NULL DEFAULT '',
    late_ms    BIGINT NOT NULL DEFAULT 0,
    disabled   BOOLEAN NOT NULL DEFAULT false,
    created_at BIGINT NOT NULL,
    updated_at BIGINT NOT NULL,
    PRIMARY KEY (org_id, name)
);

CREATE TABLE checkin_hosts (
    org_id         TEXT NOT NULL,
    checkin        TEXT NOT NULL,
    host           TEXT NOT NULL,
    first_ping_at  BIGINT NOT NULL,
    last_ping_at   BIGINT NOT NULL,
    last_exit_code BIGINT NOT NULL DEFAULT 0,
    last_late_ms   BIGINT NOT NULL DEFAULT 0,
    joined         BOOLEAN NOT NULL DEFAULT false,
    expected_at    BIGINT,
    due_at         BIGINT,
    missed_at      BIGINT,
    last_missed_at BIGINT,
    alerted        BOOLEAN NOT NULL DEFAULT false,
    down           BOOLEAN NOT NULL DEFAULT false,
    removed        BOOLEAN NOT NULL DEFAULT false,
    old_key        BOOLEAN NOT NULL DEFAULT false,
    PRIMARY KEY (org_id, checkin, host),
    FOREIGN KEY (org_id, checkin) REFERENCES checkins (org_id, name) ON DELETE CASCADE
);

-- migration-safety: allow index on a table created empty in this migration
CREATE INDEX idx_checkin_hosts_due ON checkin_hosts (org_id, due_at) WHERE due_at IS NOT NULL;

-- migration-safety: allow index on a table created empty in this migration
CREATE INDEX idx_checkin_hosts_host ON checkin_hosts (org_id, host);

CREATE TABLE checkin_pings (
    org_id       TEXT NOT NULL,
    checkin      TEXT NOT NULL,
    host         TEXT NOT NULL,
    at           BIGINT NOT NULL,
    exit_code    BIGINT,
    late_ms      BIGINT NOT NULL DEFAULT 0,
    off_schedule BOOLEAN NOT NULL DEFAULT false,
    PRIMARY KEY (org_id, checkin, host, at),
    FOREIGN KEY (org_id, checkin, host) REFERENCES checkin_hosts (org_id, checkin, host) ON DELETE CASCADE
);

-- migration-safety: allow index on a table created empty in this migration
CREATE INDEX idx_checkin_pings_recent ON checkin_pings (org_id, checkin, at DESC, host);

ALTER TABLE org_settings ADD COLUMN ping_key TEXT;
ALTER TABLE org_settings ADD COLUMN ping_key_old TEXT;
ALTER TABLE org_settings ADD COLUMN ping_key_old_until BIGINT;

UPDATE notification_routes SET kinds = '["run.failed","run.timeout","run.crashed","run.missed","run.queue_full","run.recovered","runner.offline","runner.online","runner.token_expiring","service.fatal","service.degraded","service.recovered","checkin.failed","checkin.missed","checkin.recovered","checkin.machine_missed","checkin.machine_recovered"]'
WHERE kinds = '["run.failed","run.timeout","run.crashed","run.missed","run.queue_full","run.recovered","runner.offline","runner.online","runner.token_expiring","service.fatal","service.degraded","service.recovered"]';

-- +goose Down
UPDATE notification_routes SET kinds = '["run.failed","run.timeout","run.crashed","run.missed","run.queue_full","run.recovered","runner.offline","runner.online","runner.token_expiring","service.fatal","service.degraded","service.recovered"]'
WHERE kinds = '["run.failed","run.timeout","run.crashed","run.missed","run.queue_full","run.recovered","runner.offline","runner.online","runner.token_expiring","service.fatal","service.degraded","service.recovered","checkin.failed","checkin.missed","checkin.recovered","checkin.machine_missed","checkin.machine_recovered"]';
ALTER TABLE org_settings DROP COLUMN ping_key_old_until;
ALTER TABLE org_settings DROP COLUMN ping_key_old;
ALTER TABLE org_settings DROP COLUMN ping_key;
DROP TABLE checkin_pings;
DROP TABLE checkin_hosts;
DROP TABLE checkins;
