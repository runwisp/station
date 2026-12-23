# Troubleshooting

## A daemon doesn't connect

Start with the daemon's log (`docker logs runwisp`). It says what went wrong.

| The daemon says | Fix |
| --- | --- |
| It refuses an `http://` URL | Put [TLS in front](reverse-proxy.md), or set `RUNWISP_STATION_ALLOW_INSECURE=true` on the daemon if the network is trusted. |
| Connection refused, timeout, no such host | `RUNWISP_STATION_URL` must be reachable from the machine. Inside a container, `localhost` is the container itself. |
| Connection refused to the station's own host, from a container on that host | Rootless Podman doesn't let a container reach its own host's address. Use `http://host.containers.internal:8787` as the station URL there. |
| `unauthorized` or `revoked` | The token was revoked, expired or mistyped. Create a new one on the runner page and restart the daemon with it. |
| A daemon older than 1.13.0 keeps reconnecting | Upgrade it. Older daemons can't authenticate with Station. |

### It connects, then drops

The daemon connection is a WebSocket on `/api/v1/runner/ws`. A proxy that
drops the `Upgrade` and `Connection` headers turns it into a plain request
that fails; nginx needs them set by hand (see [nginx](reverse-proxy.md#nginx)).
A proxy that closes idle connections in under 15 seconds cuts quiet daemons
off: raise its timeout, or lower `RUNWISP_HUB_HEARTBEAT_INTERVAL`.

### It's online but Station tasks don't run on it

The runner shows **runwisp.toml only**: the daemon runs without
`RUNWISP_ALLOW=station-defaults`. Add it and restart the daemon.

## Container is greyed out

The runner's daemons have no working Docker. With the Docker install, mount
`/var/run/docker.sock` and use the `runwisp/runwisp:latest-docker` image; the
editor shows the reason the daemon gave.

## Runs stay queued

1. The runner is offline: the run starts when a daemon connects. Check the
   runner page.
2. The task or the runner is at its concurrency limit: the run waits for a
   slot. The task's and the runner's running runs are on their pages.

Runs that are missing entirely (a schedule fired but nothing shows) were
probably dropped by the task's [queue size](tasks.md#concurrency), which keeps
one waiting run by default. A `run.queue_full` notification says so.

## Logs don't upload

Daemons `PUT` logs to `/_obj/...` on the address they connected to.

| Symptom | Cause |
| --- | --- |
| Uploads go to `http://` or `127.0.0.1:8787` | The proxy isn't in `RUNWISP_HTTP_TRUSTED_PROXIES`, or it rewrites `Host`. See [Reverse proxy](reverse-proxy.md#what-the-proxy-has-to-do). |
| `413` from the proxy | Its body size limit. nginx defaults to 1 MB; set `client_max_body_size 1g`. |
| Cut off after about a minute | A proxy read timeout. Traefik's default covers the whole upload. |
| `403` from Station | The upload URL expired, or the signing secret changed. |
| `507` from Station | The organization is over its storage quota (`RUNWISP_STORAGE_ORG_QUOTA`). |

## Signing in over plain HTTP

By default the session cookie is marked `Secure` only when the browser reached
the station over HTTPS, so signing in over plain `http://` on a LAN or
Tailscale address works (the cookie then travels unencrypted).

Behind a TLS proxy, the station only knows the browser used HTTPS when
`X-Forwarded-Proto: https` comes from an address in
`RUNWISP_HTTP_TRUSTED_PROXIES`. `RUNWISP_AUTH_COOKIE_SECURE=true` always marks
the cookie; browsers then drop it on `http://` addresses other than
`localhost`, and you stay signed out.

## Locked out

1. Forgot a password: [Lost password](sign-in.md#lost-password).
2. Lost the phone with the authenticator app: [Lost phone](sign-in.md#lost-phone).
3. An authenticator code is refused as wrong: the clock of the station's host
   or the phone is off. Fix it, or sign in with a recovery code.
4. Single sign-on provider down: [Locked out](sign-in.md#locked-out).
5. Lost the setup link: it's logged at every boot until the first account
   exists. Restart the station and look again.

## The station doesn't start

| Log says | Fix |
| --- | --- |
| `RUNWISP_DATABASE_URL is required` | Set it. |
| `RUNWISP_AUTH_SECRET_KEY` errors | Set it, at least 32 bytes. |
| Collation or encoding errors | The database must use the `C` (or `POSIX`) collation and UTF-8. See [Postgres requirements](backups.md#postgres-requirements). |
| `waiting for the database` | The station retries for two minutes before it gives up. The error says why: Postgres isn't running, the host in `RUNWISP_DATABASE_URL` is wrong, or the password is refused (next row). |
| `password authentication failed for user "station"` | With the bundled `compose.yml`, the `postgres-data` volume was created with an earlier `RUNWISP_DB_PASSWORD`; Postgres only reads it on first start. Put the old password back in `.env`, or, on a station with nothing to keep, `docker compose down -v` and start again. |
| `another station holds the instance lease` | Another station process uses this database, or one just stopped. It waits up to 40 seconds. Run one station per database. |

## Limits

Per organization: 5,000 runners, 100 live tokens per runner, 20,000 tasks
(trashed included), 100 schedules and 100 triggers per task, 200
notification channels, 200 routing rules, 100 roles, 10,000 members (pending
invites included), 500 live API tokens. Going past one is refused.

A task's script may be up to 256 KiB, its environment variables 64 KiB, its
description 16 KiB. One run's log is capped at 1 GiB on the station.

## Known limitations

1. Manual runs Station hasn't handed to the scheduler yet, and notifications
   still being retried, are kept in memory. A station restart at that moment
   drops them. Scheduled runs aren't affected; their state is in the
   database.
2. One station process per database. There's no clustering; after a restart
   daemons reconnect on their own.
