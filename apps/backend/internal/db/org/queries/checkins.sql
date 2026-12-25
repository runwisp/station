-- name: InsertCheckin :execrows
-- Setting one up, or its first ping. An existing check-in stays as it is.
INSERT INTO checkins (org_id, name, cron, timezone, late_ms, disabled, created_at, updated_at)
VALUES (sqlc.arg(org_id), sqlc.arg(name), sqlc.arg(cron), sqlc.arg(timezone), sqlc.arg(late_ms),
        sqlc.arg(disabled), sqlc.arg(now), sqlc.arg(now))
ON CONFLICT (org_id, name) DO NOTHING;

-- name: UpdateCheckin :exec
UPDATE checkins SET cron = sqlc.arg(cron), timezone = sqlc.arg(timezone), late_ms = sqlc.arg(late_ms),
    disabled = sqlc.arg(disabled), updated_at = sqlc.arg(now)
WHERE org_id = sqlc.arg(org_id) AND name = sqlc.arg(name);

-- name: GetCheckin :one
SELECT * FROM checkins WHERE org_id = $1 AND name = $2;

-- name: ListCheckinsByName :many
-- names_json is a JSON array of check-in names.
SELECT * FROM checkins
WHERE org_id = sqlc.arg(org_id)
  AND name IN (SELECT jsonb_array_elements_text(sqlc.arg(names_json)::text::jsonb));

-- name: CountCheckins :one
SELECT count(*) FROM checkins WHERE org_id = $1;

-- name: DeleteCheckin :execrows
DELETE FROM checkins WHERE org_id = $1 AND name = $2;

-- name: ListCheckinPage :many
-- One page of names, most in need first. The ranks and rules are those of
-- checkin.Rank, HostState and State: a down machine and one that only sent
-- tests count only when no other is left. machine '' and names_json '' do not
-- filter; after_rank -1 is the first page.
WITH machines AS (
    SELECT h.checkin, h.host, h.down, h.old_key,
           CASE WHEN h.missed_at IS NOT NULL OR h.due_at <= sqlc.arg(now)::bigint THEN 1
                WHEN h.last_exit_code <> 0 THEN 0
                WHEN c.cron = '' THEN 3
                WHEN NOT h.joined THEN 5
                WHEN h.expected_at < sqlc.arg(now)::bigint THEN 2
                ELSE 6 END AS rank
    FROM checkin_hosts h
    JOIN checkins c ON c.org_id = h.org_id AND c.name = h.checkin
    WHERE h.org_id = sqlc.arg(org_id) AND NOT h.removed
      AND (sqlc.arg(machine)::text = '' OR h.host = sqlc.arg(machine)::text)
), ranked AS (
    SELECT c.name,
           (CASE WHEN c.disabled THEN 7
                 WHEN count(m.host) = 0 THEN 4
                 ELSE COALESCE(min(m.rank) FILTER (WHERE NOT m.down AND m.rank <> 5),
                               CASE WHEN bool_or(m.down) THEN 1 ELSE 5 END) END)::bigint AS rank
    FROM checkins c
    LEFT JOIN machines m ON m.checkin = c.name
    WHERE c.org_id = sqlc.arg(org_id)
      AND (sqlc.arg(names_json)::text = ''
           OR c.name IN (SELECT jsonb_array_elements_text(NULLIF(sqlc.arg(names_json)::text, '')::jsonb)))
    GROUP BY c.name, c.disabled
    HAVING (sqlc.arg(machine)::text = '' OR count(m.host) > 0)
       AND (NOT sqlc.arg(old_key)::boolean OR bool_or(m.old_key))
       AND (sqlc.arg(q)::text = '' OR strpos(c.name, sqlc.arg(q)::text) > 0
            OR bool_or(strpos(m.host, sqlc.arg(q)::text) > 0))
)
SELECT name, rank, (SELECT count(*) FROM ranked)::bigint AS total
FROM ranked
WHERE (rank, name) > (sqlc.arg(after_rank)::bigint, sqlc.arg(after_name)::text)
ORDER BY rank, name
LIMIT sqlc.arg('limit')::bigint;

-- name: GetCheckinStats :one
-- machines: how many the org's pings name. old_key: those that last pinged
-- with a retired key.
SELECT count(DISTINCT host) FILTER (WHERE host <> '') AS machines,
       count(DISTINCT host) FILTER (WHERE old_key) AS old_key
FROM checkin_hosts WHERE org_id = $1 AND NOT removed;

-- name: SearchCheckinMachines :many
SELECT DISTINCT host FROM checkin_hosts
WHERE org_id = sqlc.arg(org_id) AND NOT removed AND host <> '' AND strpos(host, sqlc.arg(q)::text) > 0
ORDER BY host LIMIT sqlc.arg('limit')::bigint;

-- name: ListDownMachines :many
-- Machines that stopped pinging, latest first, with how many there are.
SELECT h.host, max(h.last_ping_at)::bigint AS last_ping_at,
       count(*) FILTER (WHERE h.missed_at IS NOT NULL) AS missed, count(*) AS checkins,
       count(*) OVER () AS total
FROM checkin_hosts h
JOIN checkins c ON c.org_id = h.org_id AND c.name = h.checkin
WHERE h.org_id = sqlc.arg(org_id) AND NOT h.removed AND NOT c.disabled AND c.cron <> ''
  AND h.host IN (SELECT d.host FROM checkin_hosts d WHERE d.org_id = sqlc.arg(org_id) AND d.down)
GROUP BY h.host
ORDER BY 2 DESC, h.host
LIMIT sqlc.arg('limit')::bigint;

-- name: GetCheckinHost :one
SELECT * FROM checkin_hosts WHERE org_id = $1 AND checkin = $2 AND host = $3;

-- name: CountCheckinHosts :one
-- Removed machines count too: their pings are still stored.
SELECT count(*) AS stored, count(*) FILTER (WHERE joined AND NOT removed) AS joined,
       count(*) FILTER (WHERE alerted) AS alerted
FROM checkin_hosts WHERE org_id = $1 AND checkin = $2;

-- name: ListCheckinHosts :many
-- The machines of the named check-ins; names_json is a JSON array.
SELECT * FROM checkin_hosts
WHERE org_id = sqlc.arg(org_id) AND NOT removed
  AND checkin IN (SELECT jsonb_array_elements_text(sqlc.arg(names_json)::text::jsonb))
ORDER BY checkin, host;

-- name: SaveCheckinHost :exec
INSERT INTO checkin_hosts (org_id, checkin, host, first_ping_at, last_ping_at, last_exit_code, last_late_ms,
                           joined, expected_at, due_at, missed_at, last_missed_at, alerted, down, removed, old_key)
VALUES (sqlc.arg(org_id), sqlc.arg(checkin), sqlc.arg(host), sqlc.arg(first_ping_at), sqlc.arg(last_ping_at),
        sqlc.arg(last_exit_code), sqlc.arg(last_late_ms), sqlc.arg(joined), sqlc.narg(expected_at),
        sqlc.narg(due_at), sqlc.narg(missed_at), sqlc.narg(last_missed_at), sqlc.arg(alerted),
        sqlc.arg(down), sqlc.arg(removed), sqlc.arg(old_key))
ON CONFLICT (org_id, checkin, host) DO UPDATE SET
    last_ping_at = excluded.last_ping_at, last_exit_code = excluded.last_exit_code,
    last_late_ms = excluded.last_late_ms, joined = excluded.joined, expected_at = excluded.expected_at,
    due_at = excluded.due_at, missed_at = excluded.missed_at, last_missed_at = excluded.last_missed_at,
    alerted = excluded.alerted, down = excluded.down, removed = excluded.removed, old_key = excluded.old_key;

-- name: SettleCheckinTests :many
-- A machine pings on schedule now, so those that only sent tests are not
-- expected, and drop off once their last test is older than expire. Only a
-- failed test keeps its alert, until it drops off. Returns the machines.
UPDATE checkin_hosts
SET expected_at = NULL, due_at = NULL, missed_at = NULL, last_missed_at = NULL, down = false,
    alerted = alerted AND last_exit_code <> 0 AND last_ping_at >= sqlc.arg(expire)::bigint,
    removed = removed OR last_ping_at < sqlc.arg(expire)::bigint
WHERE org_id = sqlc.arg(org_id) AND checkin = sqlc.arg(checkin) AND NOT joined
  AND (due_at IS NOT NULL OR missed_at IS NOT NULL OR (NOT removed AND last_ping_at < sqlc.arg(expire)::bigint))
RETURNING host;

-- name: RemoveCheckinHosts :execrows
-- No longer expected; the pings stay. checkin '' removes the machines from
-- every check-in.
UPDATE checkin_hosts
SET removed = true, joined = false, expected_at = NULL, due_at = NULL, missed_at = NULL,
    last_missed_at = NULL, alerted = false, down = false, old_key = false
WHERE org_id = sqlc.arg(org_id) AND NOT removed
  AND (sqlc.arg(checkin)::text = '' OR checkin = sqlc.arg(checkin)::text)
  AND host IN (SELECT jsonb_array_elements_text(sqlc.arg(hosts_json)::text::jsonb));

-- name: ListAlertedCheckins :many
-- The check-ins with an alert of their own out for one of the machines.
SELECT DISTINCT checkin FROM checkin_hosts
WHERE org_id = sqlc.arg(org_id) AND alerted
  AND (sqlc.arg(checkin)::text = '' OR checkin = sqlc.arg(checkin)::text)
  AND host IN (SELECT jsonb_array_elements_text(sqlc.arg(hosts_json)::text::jsonb));

-- name: ListDownHosts :many
-- The machines that are down on a check-in, '' for any.
SELECT DISTINCT host FROM checkin_hosts
WHERE org_id = sqlc.arg(org_id) AND down
  AND (sqlc.arg(checkin)::text = '' OR checkin = sqlc.arg(checkin)::text);

-- name: ListMachineCheckins :many
-- The check-ins that expect pings from a machine.
SELECT h.checkin FROM checkin_hosts h
JOIN checkins c ON c.org_id = h.org_id AND c.name = h.checkin
WHERE h.org_id = $1 AND h.host = $2 AND NOT h.removed AND NOT c.disabled AND c.cron <> ''
ORDER BY h.checkin;

-- name: ClearMachineDown :execrows
UPDATE checkin_hosts SET down = false WHERE org_id = $1 AND host = $2 AND down;

-- name: ListDueCheckinHosts :many
-- Machines whose ping is overdue, served by idx_checkin_hosts_due.
SELECT * FROM checkin_hosts
WHERE org_id = sqlc.arg(org_id) AND due_at IS NOT NULL AND due_at <= sqlc.arg(now)
ORDER BY due_at
LIMIT sqlc.arg('limit')::bigint;

-- name: AdvanceCheckinHost :execrows
-- The scheduler moves an overdue machine to its next expected ping, as missed
-- or, when the station was down itself, just on. The WHERE on the old due_at
-- makes a concurrent ping (or a second pass) win.
UPDATE checkin_hosts
SET missed_at = CASE WHEN sqlc.arg(missed)::boolean THEN COALESCE(missed_at, due_at) ELSE missed_at END,
    last_missed_at = CASE WHEN sqlc.arg(missed)::boolean THEN due_at ELSE last_missed_at END,
    expected_at = sqlc.narg(expected_at), due_at = sqlc.narg(due_at)
WHERE org_id = sqlc.arg(org_id) AND checkin = sqlc.arg(checkin) AND host = sqlc.arg(host)
  AND due_at = sqlc.arg(old_due_at);

-- name: MarkCheckinHostsAlerted :exec
UPDATE checkin_hosts SET alerted = true
WHERE org_id = sqlc.arg(org_id) AND checkin = sqlc.arg(checkin) AND missed_at IS NOT NULL
  AND host IN (SELECT jsonb_array_elements_text(sqlc.arg(hosts_json)::text::jsonb));

-- name: MarkMachinesDown :many
-- A machine is down once two of its check-ins were missed since its last ping
-- of any. All it misses is then covered by one alert. Returns the rows that
-- turned, with whether the machine was down before and whether the check-in
-- had an alert of its own out for it.
WITH seen AS (
    SELECT h.host, max(h.last_ping_at) AS last_ping_at, bool_or(h.down) AS was_down
    FROM checkin_hosts h
    WHERE h.org_id = sqlc.arg(org_id)
      AND h.host IN (SELECT jsonb_array_elements_text(sqlc.arg(hosts_json)::text::jsonb))
    GROUP BY h.host
), missed AS (
    SELECT h.checkin, h.host, h.alerted, s.was_down, s.last_ping_at,
           count(*) OVER (PARTITION BY h.host) AS n
    FROM checkin_hosts h
    JOIN seen s ON s.host = h.host
    WHERE h.org_id = sqlc.arg(org_id) AND h.missed_at IS NOT NULL AND h.last_missed_at > s.last_ping_at
)
UPDATE checkin_hosts u SET down = true, alerted = false
FROM missed m
WHERE u.org_id = sqlc.arg(org_id) AND u.checkin = m.checkin AND u.host = m.host AND NOT u.down AND m.n >= 2
RETURNING u.checkin, u.host, m.alerted::boolean AS had_alert, m.was_down::boolean AS was_down,
          m.last_ping_at::bigint AS last_ping_at, m.n::bigint AS missed;

-- name: MarkOldPingKey :exec
-- A rotation retired the key every machine last pinged with.
UPDATE checkin_hosts SET old_key = true WHERE org_id = $1 AND NOT old_key;

-- name: InsertCheckinPing :exec
INSERT INTO checkin_pings (org_id, checkin, host, at, exit_code, late_ms, off_schedule)
VALUES (sqlc.arg(org_id), sqlc.arg(checkin), sqlc.arg(host), sqlc.arg(at), sqlc.narg(exit_code),
        sqlc.arg(late_ms), sqlc.arg(off_schedule))
ON CONFLICT (org_id, checkin, host, at) DO NOTHING;

-- name: DeleteMissedCheckinPing :exec
-- The ping that was missed came after all.
DELETE FROM checkin_pings
WHERE org_id = $1 AND checkin = $2 AND host = $3 AND at = $4 AND exit_code IS NULL;

-- name: PruneCheckinPings :exec
-- Keeps a machine's newest keep pings.
DELETE FROM checkin_pings d
WHERE d.org_id = sqlc.arg(org_id) AND d.checkin = sqlc.arg(checkin) AND d.host = sqlc.arg(host)
  AND d.at < (SELECT p.at FROM checkin_pings p
            WHERE p.org_id = sqlc.arg(org_id) AND p.checkin = sqlc.arg(checkin) AND p.host = sqlc.arg(host)
            ORDER BY p.at DESC OFFSET sqlc.arg(keep)::bigint - 1 LIMIT 1);

-- name: ListCheckinPingsPage :many
-- One page of a check-in's pings, newest first, after the (at, host) cursor,
-- within [from_at, to_at); only_host '' lists every machine, only_bad the
-- failed and missed ones.
SELECT host, at, exit_code, late_ms, off_schedule FROM checkin_pings
WHERE org_id = sqlc.arg(org_id) AND checkin = sqlc.arg(checkin)
  AND (sqlc.arg(only_host)::text = '' OR host = sqlc.arg(only_host)::text)
  AND (NOT sqlc.arg(only_bad)::bool OR exit_code IS DISTINCT FROM 0)
  AND at >= sqlc.arg(from_at)::bigint AND at < sqlc.arg(to_at)::bigint
  AND (at, host) < (sqlc.arg(before_at)::bigint, sqlc.arg(before_host)::text)
ORDER BY at DESC, host DESC
LIMIT sqlc.arg('limit')::bigint;

-- name: ListCheckinRunsSince :many
-- The scheduled pings and missed ones since from_at, oldest first, for the
-- history bars.
SELECT host, at, exit_code, late_ms FROM checkin_pings
WHERE org_id = sqlc.arg(org_id) AND checkin = sqlc.arg(checkin) AND at >= sqlc.arg(from_at)::bigint
  AND (sqlc.arg(only_host)::text = '' OR host = sqlc.arg(only_host)::text) AND NOT off_schedule
ORDER BY at;

-- name: GetPingKeys :one
SELECT ping_key, ping_key_old, ping_key_old_until FROM org_settings WHERE org_id = $1;

-- name: SetPingKeys :exec
INSERT INTO org_settings (org_id, ping_key, ping_key_old, ping_key_old_until)
VALUES (sqlc.arg(org_id), sqlc.narg(ping_key), sqlc.narg(ping_key_old), sqlc.narg(ping_key_old_until))
ON CONFLICT (org_id) DO UPDATE SET
    ping_key = excluded.ping_key, ping_key_old = excluded.ping_key_old,
    ping_key_old_until = excluded.ping_key_old_until;

-- name: EnsurePingKey :one
-- The org's ping key, created on first use; a concurrent first use keeps
-- whichever key won.
INSERT INTO org_settings (org_id, ping_key) VALUES (sqlc.arg(org_id), sqlc.arg(ping_key)::text)
ON CONFLICT (org_id) DO UPDATE SET ping_key = COALESCE(org_settings.ping_key, excluded.ping_key)
RETURNING ping_key, ping_key_old, ping_key_old_until;
