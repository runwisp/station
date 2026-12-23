# Backups and upgrades

## What to back up

1. The Postgres database. Everything except log files lives there: accounts,
   organizations, runners, tasks, runs, notification settings, the audit log.
2. The data directory (`RUNWISP_DATA_DIR`, the `station-data` volume with the
   bundled `compose.yml`). It holds the log archives under `blobs/`.
3. `RUNWISP_AUTH_SECRET_KEY`, and `RUNWISP_NOTIFY_SECRET_KEY` /
   `RUNWISP_STORAGE_SECRET` if you set them. Notification channel credentials
   are encrypted with the notify key, which is derived from the auth secret
   unless `RUNWISP_NOTIFY_SECRET_KEY` is set. Restored without that key, a
   station can't read any channel's webhook URL, bot token or password, and
   without the auth secret authenticator apps stop working for
   [two-factor sign-in](#rotating-the-auth-secret).

Sessions, runner tokens and API tokens are stored as SHA-256 digests and
survive a restore with or without the secret.

### With compose

`pg_dump` runs fine while the station is up.

```sh
docker compose exec -T postgres pg_dump -Fc -U station station > station-$(date +%F).dump
docker run --rm -v runwisp-station_station-data:/v -v "$PWD":/b alpine \
    tar -C /v -czf /b/station-data-$(date +%F).tgz .
```

The volume is named after the compose project (`runwisp-station_` above);
`docker volume ls` shows yours.

### On a schedule

Station can run its own backups. Connect the station's host as a runner
with the binary install (the script needs the host's `docker`, which a
daemon in a container doesn't have), then create a Script task on it that
runs **Without a container**, with a schedule like `0 3 * * *`:

```sh
set -e
cd /srv/runwisp-station        # the directory with compose.yml
mkdir -p backups
docker compose exec -T postgres pg_dump -Fc -U station station > backups/station-$(date +%F).dump
docker run --rm -v runwisp-station_station-data:/v -v "$PWD/backups":/b alpine \
    tar -C /v -czf /b/station-data-$(date +%F).tgz .
find backups -mtime +14 -delete # keep two weeks
```

A failed backup is a failed run, so a notification rule for `run.failed` on
the task tells you about it. Copy `backups/` off the host too; a backup on the
same disk doesn't survive losing it.

### Without compose

```sh
pg_dump -Fc -d "$RUNWISP_DATABASE_URL" > /backup/station-$(date +%F).dump
tar -C /var/lib -czf /backup/station-data-$(date +%F).tgz runwisp-station
```

Use a `pg_dump` at least as new as the server; an older one refuses a newer
server.

## Restore

Stop the station first, and start it again with the same secrets the backup
was taken with.

```sh
docker compose stop station
docker compose exec -T postgres pg_restore --clean --if-exists -U station -d station < station-2026-10-21.dump
docker run --rm -v runwisp-station_station-data:/v -v "$PWD":/b alpine \
    sh -c 'find /v -mindepth 1 -delete && tar -C /v -xzf /b/station-data-2026-10-21.tgz'
docker compose start station
```

Without compose, the same steps:

```sh
systemctl stop runwisp-station
pg_restore --clean --if-exists -d "$RUNWISP_DATABASE_URL" /backup/station-2026-10-21.dump
rm -rf /var/lib/runwisp-station
tar -C /var/lib -xzf /backup/station-data-2026-10-21.tgz
chown -R runwisp-station: /var/lib/runwisp-station
systemctl start runwisp-station
```

The dump carries the station's instance lease, which runs out 30 seconds
after its last renewal. A station started within that window logs
`another station holds the instance lease` and waits for it, then starts.

Restoring to a new server moves the [license key](administration.md#license-key)
along with it.

## Upgrades

Take a backup, then:

```sh
docker compose pull && docker compose up -d
```

The database is migrated at boot. Migrations never hold a lock that blocks
writes for long: a step that can't get its lock within 2 seconds backs off and
tries again. Daemons reconnect on their own.

`compose.yml` tracks the `0` tag, the latest release before 1.0. Pin a full
version (`docker.io/runwisp/station:X.Y.Z`) if you want to choose when upgrades
happen. A `compose.yml` from Station 0.1 says `station:0.1` and stays on 0.1.x
until you change it.

### Before 1.0

Upgrading is always safe. Any release upgrades in place from any earlier one,
and keeps working with every daemon from 1.13.0 on, so daemons never have to be
upgraded at the same time as Station. The daemon protocol only grows: older
messages get deprecated but stay accepted. What can still change between 0.x
releases is the [REST API](api.md). The [changelog](../CHANGELOG.md) lists
every change and says when one needs something from you.

1.0 is the one upgrade that drops what was deprecated before it. Its release
notes will list all of it in advance.

### Downgrades

Migrations only run forward. To go back, stop the station,
[restore](#restore) the backup from before the upgrade, and start the older
version. Anything written since the upgrade is lost.

### Upgrading Postgres

Upgrading Postgres is separate from upgrading Station. Changing the
`postgres:18` tag in `compose.yml` to a newer major does not upgrade the data
in the `postgres-data` volume: dump before, restore into the new server after
(or use `pg_upgrade`).

## Postgres requirements

Station is tested against Postgres 18. The database must use the `C`
collation and UTF-8, because IDs are ULIDs that sort bytewise. Station checks
this at boot and refuses anything else. To create one by hand:

```sql
CREATE DATABASE station TEMPLATE template0 LOCALE 'C' ENCODING 'UTF8';
```

The role needs `CREATE` on that database. Station creates two schemas,
`platform` (users, organizations, sessions) and `org` (every organization's
runners, tasks and runs), and migrates them itself.

It opens up to `RUNWISP_DATABASE_MAX_CONNS` (32) connections for organization
data, 8 more for the platform schema, and a few while migrating. Leave room
for them in the server's `max_connections`.

Then run the image without compose:

```sh
echo "RUNWISP_AUTH_SECRET_KEY=$(openssl rand -hex 32)" > station.env
echo "RUNWISP_DATABASE_URL=postgres://station:secret@db.internal/station" >> station.env
docker run -d --name runwisp-station --restart=unless-stopped \
  --env-file station.env -p 8787:8787 -v station-data:/data \
  docker.io/runwisp/station:0
```

The setup link is in `docker logs runwisp-station`. Keep `station.env`: the
same secret is needed for every restart and restore.

Only one station process runs per database. The running one holds a lease; a
second waits up to 40 seconds and then exits with an error naming the holder.

## Rotating the auth secret

`RUNWISP_AUTH_SECRET_KEY` doesn't protect sessions or tokens, so changing it
signs nobody out. It does invalidate:

1. notification channel credentials, unless `RUNWISP_NOTIFY_SECRET_KEY` is
   set. They have to be entered again.
2. log upload and download URLs already handed out, unless
   `RUNWISP_STORAGE_SECRET` is set. Runs going on at that moment can't upload
   their logs.
3. pending email verification, password reset and invite links.
4. single sign-on refresh tokens. Those users sign in again at their next
   session check.
5. authenticator apps set up for
   [two-factor sign-in](sign-in.md#two-factor-sign-in). Those users still need
   a code, but only their recovery codes work. Signed in, they turn two-factor
   sign-in off and on again to set up the app. Without a recovery code, use
   [`station reset-two-factor`](sign-in.md#lost-phone).

Changing `RUNWISP_NOTIFY_SECRET_KEY` or `RUNWISP_STORAGE_SECRET`, including
setting one for the first time, does the same to what it covers.
