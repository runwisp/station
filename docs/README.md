# RunWisp Station docs

Station is the control plane for [RunWisp](https://github.com/runwisp/runwisp)
daemons. Each machine runs a daemon; every daemon dials into Station; you
schedule, run, stop and watch everything from one dashboard instead of SSHing
into each box.

These docs assume a station that's already running. They are also built into
every station's dashboard under **Docs**.

## How the pieces fit

![Browsers and API clients reach Station over HTTPS; daemons on web-01, web-02 and db-01 open a WebSocket to it. Station keeps its data in Postgres and the log archives the daemons upload.](images/overview.svg)

Daemons connect out to Station, so the machines need no open ports.
Station decides what runs when and sends it to a daemon; the daemon runs it
and reports back with status and logs.

## Words used everywhere

| | |
| --- | --- |
| Organization | A team's own space: runners, tasks, members, notification settings. One station can host many; members of one never see another's. |
| Daemon | The RunWisp process on one machine. It runs the work. |
| Runner | What you create in Station: a name and a token. Tasks belong to a runner. One or many daemons connect with its token. |
| Machine | A daemon connected to Station, whatever it runs on. The [license](administration.md#license-key) counts how many are connected; a daemon that's offline or removed doesn't count. |
| Task | A script and the rules for when and how it runs. A script (in a container or not) or an HTTP request. |
| Service | A task that should always be running, like a queue worker. The daemon restarts it when it exits. |
| Run | One execution of a task, numbered per task (`#42`). Has a status, an exit code and a log. |
| Schedule | A cron expression with a time zone that starts runs of a task. |
| Trigger | A rule that starts another task when a run succeeds, fails or finishes. |

## Pages

Using Station:

1. [Runners and daemons](runners.md): connecting machines, load-balanced and
   fan-out, runner tokens, rolling out to a fleet.
2. [Tasks](tasks.md): types, runwisp.toml vs. Station tasks, concurrency,
   retries, timeouts.
3. [Schedules and triggers](schedules.md): cron syntax, time zones, missed
   ticks, chaining tasks.
4. [Services](services.md): long-running processes.
5. [Check-ins](check-ins.md): alerts for cron jobs and timers that run outside
   RunWisp.
6. [Runs and logs](runs.md): run statuses, stopping and rerunning, log
   storage, search, retention.
7. [Log search](log-search.md): searching every run's logs at once, query
   syntax, limits.
8. [Notifications](notifications.md): channels, routing rules, what triggers
   what.
9. [Members and access](access.md): organizations, invites, roles,
   permissions, API tokens, audit log.
10. [REST API](api.md): authentication, starting runs from scripts and CI.

Running a station:

1. [Administration](administration.md): the Station page, the first account,
   the license, deleting organizations and accounts.
2. [Email and single sign-on](sign-in.md): SMTP, OpenID Connect, signup
   modes, lost passwords.
3. [Reverse proxy](reverse-proxy.md): TLS with Caddy, nginx or Traefik.
4. [Backups and upgrades](backups.md): what to back up, restoring,
   upgrading, Postgres.
5. [Monitoring](monitoring.md): health checks, Prometheus metrics, update check.
6. [Configuration](configuration.md): every environment variable.
7. [Troubleshooting](troubleshooting.md): daemons that won't connect, logs
   that won't upload, sign-in problems, limits.

The REST API reference is served by every station at `/api-docs/`.

For contributors: [Architecture](ARCHITECTURE.md),
[Development](DEVELOPMENT.md), [Protocol compatibility](PROTOCOL-COMPAT.md).
