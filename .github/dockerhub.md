# RunWisp Station

[RunWisp Station](https://runwisp.com/station/) is a self-hosted job scheduler and cron dashboard for many servers. Schedule cron jobs, run scripts and keep services up, follow their logs live, and get an alert on Slack, Microsoft Teams, PagerDuty, Discord, Telegram or email when a run fails.

It's an alternative to Rundeck and Cronicle that runs as one container plus Postgres. Every server runs the [RunWisp daemon](https://hub.docker.com/r/runwisp/runwisp), which dials out to Station, so your servers need no open ports or SSH keys.

![RunWisp Station cron job dashboard with four online servers, recent job runs and upcoming scheduled tasks](https://raw.githubusercontent.com/runwisp/station/main/docs/assets/station-overview.webp)

## Quick start

```bash
mkdir -p station && cd station
curl -fsSLO https://raw.githubusercontent.com/runwisp/station/main/compose.yml
grep -qs '^RUNWISP_AUTH_SECRET_KEY=' .env || echo "RUNWISP_AUTH_SECRET_KEY=$(openssl rand -hex 32)" >> .env
grep -qs '^RUNWISP_DB_PASSWORD=' .env || echo "RUNWISP_DB_PASSWORD=$(openssl rand -hex 24)" >> .env
docker compose up -d
docker compose logs station | grep setup=
```

The last command prints a one-time setup link. Open it to create the owner account, then **Runners → Connect runner** gives you the command to run on each server.

Port 8787 is open to anyone who can reach the server until you turn on HTTPS, which takes [three lines in `.env`](https://github.com/runwisp/station#quick-start).

## Tags

- `latest`, `X`, `X.Y` - the newest stable release in that range
- `X.Y.Z` - one exact release

amd64 and arm64, signed with cosign, with SBOM and provenance.

## Links

- [Website](https://runwisp.com/station/)
- [Docs](https://github.com/runwisp/station/blob/main/docs/README.md)
- [Install with your own Postgres](https://github.com/runwisp/station/blob/main/docs/install.md#container-with-your-own-postgres)
- [Settings](https://github.com/runwisp/station/blob/main/docs/configuration.md)
- [GitHub](https://github.com/runwisp/station) - source, releases, issues

Free with any number of servers and users. Fair Source ([FCL-1.0](https://github.com/runwisp/station/blob/main/LICENSE)), and each release becomes AGPL-3.0 two years after it ships.
