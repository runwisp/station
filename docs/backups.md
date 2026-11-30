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
   station can't read any channel's webhook URL, bot token or password.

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

`compose.yml` tracks the `0.1` tag (the latest 0.1.x release). Pin a full
version (`ghcr.io/runwisp/station:X.Y.Z`) if you want to choose when upgrades
happen.

### Before 1.0

