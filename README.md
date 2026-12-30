<div align="center">

<h1><picture><source media="(prefers-color-scheme: dark)" srcset="docs/assets/station-logo-dark.webp"><img alt="RunWisp Station" src="docs/assets/station-logo.webp" height="120"></picture></h1>

**Every cron job on every server, in one dashboard.**

RunWisp Station is a self-hosted job scheduler and cron dashboard for many servers. Schedule cron jobs, run scripts and keep services up, follow their logs live, and get an alert on Slack, Microsoft Teams, PagerDuty, Discord, Telegram or email when a run fails. It's an alternative to Rundeck and Cronicle that runs as one container plus Postgres, and your servers need no open ports or SSH keys.

[runwisp.com](https://runwisp.com/station/) · [Docs](docs/README.md) · [Docker Hub](https://hub.docker.com/r/runwisp/station) · [Quick Start](#quick-start) · [Features](#features) · [Alternatives](#alternatives) · [FAQ](#faq)

[![Latest release](https://img.shields.io/github/v/release/runwisp/station?include_prereleases&sort=semver&label=release&color=00ADD8&logo=github&logoColor=white)](https://github.com/runwisp/station/releases)
[![CI](https://img.shields.io/github/actions/workflow/status/runwisp/station/ci.yml?branch=main&label=CI&logo=githubactions&logoColor=white)](https://github.com/runwisp/station/actions/workflows/ci.yml)
[![Docker Hub](https://img.shields.io/docker/v/runwisp/station?sort=semver&label=docker&color=2496ED&logo=docker&logoColor=white)](https://hub.docker.com/r/runwisp/station)

</div>

---

Every server runs the [RunWisp daemon](https://github.com/runwisp/runwisp), a single-binary replacement for `crond` and `supervisord`. The daemon dials out to Station over a WebSocket, so it works behind NAT and firewalls, and Station decides what runs where. A server that's offline gets its runs when it reconnects.

<div align="center">
<img alt="RunWisp Station cron job dashboard with four online servers, a chart of runs over the last 24 hours, recent job runs and upcoming scheduled tasks" src="docs/assets/station-overview.webp" width="780">
<p><em>The overview: which servers are online, what ran in the last 24 hours and what runs next.</em></p>
</div>

## Quick Start

Save this as `compose.yml` (the same file as [`compose.yml`](compose.yml) in this repo, which has more comments):

```yaml
name: runwisp-station

services:
  station:
    image: docker.io/runwisp/station:0
    environment:
      RUNWISP_AUTH_SECRET_KEY: ${RUNWISP_AUTH_SECRET_KEY:?set RUNWISP_AUTH_SECRET_KEY in .env (openssl rand -hex 32)}
      RUNWISP_DATABASE_URL: postgres://station:${RUNWISP_DB_PASSWORD}@postgres:5432/station?sslmode=disable
      RUNWISP_DASH_URL: ${RUNWISP_DASH_URL:-}
      RUNWISP_DATA_DIR: /data
      RUNWISP_HTTP_TRUSTED_PROXIES: ${RUNWISP_HTTP_TRUSTED_PROXIES:-caddy}
    ports:
      - "${RUNWISP_HTTP_PUBLISH:-8787}:8787" # dashboard, API, daemon WebSocket
    volumes:
      - station-data:/data
    depends_on:
      postgres:
        condition: service_healthy
    healthcheck:
      test: ["CMD", "/station", "healthcheck"]
      interval: 10s
      timeout: 5s
      retries: 3
      start_period: 30s
    restart: unless-stopped

  postgres:
    image: docker.io/library/postgres:18
    environment:
      POSTGRES_USER: station
      POSTGRES_PASSWORD: ${RUNWISP_DB_PASSWORD:?set RUNWISP_DB_PASSWORD in .env (openssl rand -hex 24)}
      POSTGRES_DB: station
      POSTGRES_INITDB_ARGS: "--locale=C --encoding=UTF8"
    volumes:
      - postgres-data:/var/lib/postgresql
    healthcheck:
      test:
        [
          "CMD",
          "pg_isready",
          "-h",
          "127.0.0.1",
          "-U",
          "station",
          "-d",
          "station",
        ]
      interval: 5s
      timeout: 5s
      retries: 10
      start_period: 30s
    stop_grace_period: 30s
    restart: unless-stopped

  # HTTPS in front of the station; runs with COMPOSE_PROFILES=tls.
  caddy:
    image: docker.io/library/caddy:2
    profiles: [tls]
    environment:
      RUNWISP_DOMAIN: ${RUNWISP_DOMAIN:-}
    entrypoint: ["/bin/sh", "-c"]
    command:
      - >-
        [ -n "$$RUNWISP_DOMAIN" ] || { echo "set RUNWISP_DOMAIN in .env" >&2; exit 1; };
        exec caddy reverse-proxy --from "$$RUNWISP_DOMAIN" --to station:8787
    ports:
      - "80:80"
      - "443:443"
      - "443:443/udp"
    volumes:
      - caddy-data:/data
    depends_on:
      - station
    restart: unless-stopped

volumes:
  station-data:
  postgres-data:
  caddy-data:
```

Then, next to it:

```sh
grep -qs '^RUNWISP_AUTH_SECRET_KEY=' .env || echo "RUNWISP_AUTH_SECRET_KEY=$(openssl rand -hex 32)" >> .env
grep -qs '^RUNWISP_DB_PASSWORD=' .env || echo "RUNWISP_DB_PASSWORD=$(openssl rand -hex 24)" >> .env
docker compose up -d        # or: podman-compose up -d
```

The first two lines only add what `.env` doesn't have yet, so running them again is safe: Postgres keeps the password its volume was created with.

The station logs a one-time setup link at boot (`docker compose logs station | grep setup=`). Open it to create the owner account. On a remote server, open the server's address (`http://<server>:8787`) and paste the link there. Then **Runners → Connect runner** gives you the command to run on each server.

For HTTPS, point a domain at the server and add three lines to `.env`, then `docker compose up -d` again. Caddy gets a Let's Encrypt certificate and serves the station on port 443:

```sh
COMPOSE_PROFILES=tls
RUNWISP_DOMAIN=station.example.com
RUNWISP_HTTP_PUBLISH=127.0.0.1:8787
```

Docker publishes ports past ufw and firewalld rules. Without the HTTPS lines, port 8787 is open to anyone who can reach the server.

If you already have Postgres, you can [run the image alone](docs/install.md#container-with-your-own-postgres). The [quick start](docs/getting-started.md) goes on from here to the first task and alert. The [docs](docs/README.md) cover [HTTPS](docs/reverse-proxy.md), [backups and upgrades](docs/backups.md) and [every setting](docs/configuration.md), and are built into the dashboard at `/docs`.

## Features

### Scheduling across servers

- Cron schedules with time zones, seconds, `@every 1h30m`, `L`, `W` and `FRI#3`; a time skipped or repeated by a DST change runs exactly once
- Shell scripts, Docker containers, Docker Compose stacks and HTTP requests
- Always-on services next to cron jobs, restarted when they exit, with status combined across servers
- Manual runs with inputs, retries, timeouts, trigger chains and per-task concurrency limits
- Run a task on one server of a group (load-balanced) or on all of them (fan-out)
- Jobs for an offline server wait until it reconnects
- Every change to a task keeps the version before it, to compare and restore
- Tasks from each server's `runwisp.toml` sync up on connect; tasks created in the dashboard or REST API run on the servers you allow

### Logs

- Live tail of a run in the browser
- Search the logs of every run on every server at once
- Exit code, duration and the full log of past runs, trimmed by count or age

### Teams and access

- Organizations, invites, roles with fine-grained permissions and API tokens
- Two-factor sign-in with an authenticator app, and recovery codes
- Single sign-on with any OpenID Connect provider: Google, Keycloak, Authentik, Zitadel, Auth0 and the like for free; Microsoft Entra ID, Okta and other enterprise providers with a license key
- Audit log of who changed and who ran what (with a license key)

### Alerts

- Slack, Microsoft Teams, PagerDuty, Discord, Telegram, ntfy, Gotify, Pushover, webhooks, email and an in-app inbox
- Routing rules by event, severity and task name: `backup-*` failures to one channel, the rest to another

### Operations

- One Go binary serves the dashboard, REST API, live logs and the daemon WebSocket on one port
- Postgres, migrated at boot; `compose.yml` runs one alongside
- Signed multi-arch container image (amd64, arm64) with SBOM and provenance
- `/healthz`, `/readyz` and Prometheus `/metrics` on a separate port
- REST API reference served at `/api-docs/`

## Alternatives

| Coming from                | What Station does differently                                                                                                                                                                         |
| -------------------------- | ----------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| crontab on each server     | One dashboard for the jobs on every server, with exit codes, full logs and alerts. [Move a crontab](docs/crontab.md) into `runwisp.toml`.                                  |
| Rundeck                    | Servers connect out to Station, so there are no SSH keys to hand out and no inbound ports to open. The same daemon keeps long-running services up, not only jobs. One Go binary and Postgres, no JVM. |
| Cronicle                   | Cronicle v1 gets no fixes or security patches after December 31, 2026 ([how to migrate](https://runwisp.com/blog/cronicle-end-of-life-migrate-xyops/)). Station adds always-on services next to cron jobs, Docker and Compose tasks, and single sign-on with any OIDC provider.                                                                                            |
| Jenkins as a cron server   | Made for scheduled jobs: time zones, DST, retries, timeouts, concurrency limits, runs queued for offline servers. No pipelines or plugins to maintain.                                                |
| Healthchecks.io, Cronitor  | Those only hear from a job when it pings. Station runs the job itself, so you also get its exit code and the whole log. Jobs that stay outside RunWisp can ping a [check-in](docs/check-ins.md).      |
| supervisord on each server | The daemon restarts services that exit and runs your cron jobs too, and one dashboard covers every server.                                                                                            |

## Station or just the daemon?

|                  | RunWisp daemon                | RunWisp daemon + Station                          |
| ---------------- | ----------------------------- | ------------------------------------------------- |
| Hosts            | One                           | All of them in one dashboard                      |
| Task definitions | `runwisp.toml` on the host    | `runwisp.toml`, or the dashboard and REST API     |
| Who schedules    | The daemon                    | Station; daemons run what it dispatches           |
| Sign-in          | One password (plus read-only) | Accounts, organizations, roles, invites, OIDC SSO |
| Audit log        | No                            | With a license key                                |
| Storage          | Local SQLite                  | Postgres                                          |

For one server the daemon alone is enough. It has its own web UI and terminal UI.

## FAQ

### What is RunWisp Station?

A self-hosted web dashboard and scheduler for cron jobs, scripts and long-running services across many servers. It is the multi-server companion to the RunWisp daemon.

### How do I manage cron jobs on multiple servers?

Install the RunWisp daemon on each server and connect it to Station; the dashboard's **Connect runner** wizard gives you the command. Each server's existing jobs can stay in its `runwisp.toml` and show up in Station, or you create them in the dashboard and pick which servers run them.

### Is there a web UI for crontab?

Yes. Move a server's crontab into the daemon's `runwisp.toml` ([how](docs/crontab.md)) and its jobs show up in Station with every run's exit code, duration and log. You can also create and edit cron jobs in the dashboard, and run them by hand.

### How do I get an alert when a cron job fails?

Add a notification channel (Slack, Microsoft Teams, PagerDuty, Discord, Telegram, ntfy, Gotify, Pushover, a webhook or email) and a rule for it. The alert has the exit code and a link to the run's log, and a second one says when the job works again. See [notifications](docs/notifications.md).

### Do my servers need open ports or SSH access?

No. Each daemon opens one outbound WebSocket to Station and authenticates with a runner token. Station never logs in to your servers.

### What happens when a server goes offline?

Its scheduled runs wait and start when it reconnects, one per task by default so an every-minute job doesn't pile up overnight. Station sends a `runner.offline` alert.

### Do I need Station to use RunWisp?

No. The daemon works on its own. Station is for teams and for managing many daemons.

### Is it free? Is it open source?

Free with any number of machines and users; a few team features need a license key, which is free during Early Access. The source is public under a Fair Source license that turns into AGPL-3.0 two years after each release; see [License](#license).

### What does pre-1.0 mean for me?

REST API endpoints and fields can still change between 0.x releases. What upgrades promise until 1.0 is in [Before 1.0](docs/backups.md#before-10).

### Does it need a database?

Yes, Postgres. `compose.yml` runs one next to the station. To use your own server instead, point `RUNWISP_DATABASE_URL` at it ([Postgres requirements](docs/install.md#postgres-requirements)).

### Can I run it without Docker?

Yes. Every [release](https://github.com/runwisp/station/releases) has static `station` binaries for Linux amd64 and arm64, signed with cosign. It needs a Postgres; [Binary with systemd](docs/install.md#binary-with-systemd) has the steps.

## Documentation

- [`docs/`](docs/README.md): the user docs, from the first task to backups.
- [`docs/ARCHITECTURE.md`](docs/ARCHITECTURE.md): how it works inside.
- [`docs/DEVELOPMENT.md`](docs/DEVELOPMENT.md): hacking on Station.
- [`docs/PROTOCOL-COMPAT.md`](docs/PROTOCOL-COMPAT.md): evolving the daemon
  protocol without breaking older daemons.
- [`CHANGELOG.md`](CHANGELOG.md): what changed in each release.
- [`SECURITY.md`](SECURITY.md): reporting a vulnerability.
- [`CONTRIBUTING.md`](CONTRIBUTING.md): building, testing and the terms for contributions.
- [`AGENTS.md`](AGENTS.md): contributor guide (humans and coding agents).

## License

[Fair Source](https://fair.io), under the [Fair Core License 1.0](LICENSE), with AGPL-3.0 as its future license. Free with any number of machines and users. The audit log, custom roles, permissions given to a single member and sign-in through enterprise identity providers (Microsoft Entra ID, ADFS, Okta, Ping and the like) need a license key. Keys are free during Early Access: get one at <https://license.runwisp.com> and set it on the Station page or in `RUNWISP_LICENSE_KEY`. You may fork and modify it for your own use, but not sell it as a competing product or service, or bypass the license key. Each release becomes AGPL-3.0-or-later two years after it ships. The daemon protocol types in `apps/backend/internal/protocol/daemon` are Apache-2.0.

Release builds check for a newer Station release every few hours, sending an anonymous ping with installation counts; `RUNWISP_CHECK_UPDATES=false` turns it off. Details in [`docs/monitoring.md`](docs/monitoring.md#update-check).

---

<div align="center">

[runwisp.com](https://runwisp.com) · [RunWisp daemon](https://github.com/runwisp/runwisp) · [Releases](https://github.com/runwisp/station/releases) · [Report a bug](https://github.com/runwisp/station/issues)

</div>
