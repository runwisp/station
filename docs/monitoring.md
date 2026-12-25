# Monitoring

Station tells you when a backup fails or a server disappears. It can't tell you when
Station itself is down, and while it's down, nothing on a schedule starts. So let something
else keep an eye on it. That takes five minutes and one web address.

This page is for whoever runs the station.

## Watch the station from outside

This address answers while the station is up, without a sign-in:

```sh
curl https://station.example.com/healthz
```

The answer contains `"status":"ok"`. Give the address to an uptime service
such as UptimeRobot or Uptime Kuma, with a check every few minutes. The service should run
somewhere else than the station. If it's on the same machine, both are gone at the same time.

If you have no such service, use cron on another server. This line checks every 5 minutes and
sends a message to your phone with [ntfy](channels.md#ntfy) when there's no answer:

```text
*/5 * * * * curl -fsS -m 10 --retry 3 -o /dev/null https://station.example.com/healthz || curl -d "Station is down" https://ntfy.sh/acme-alerts-7k2m9
```

To see that it works, stop the station with `docker compose stop station`, wait for the
message, and start it again with `docker compose start station`.

When the station comes back, the daemons connect again by themselves. [When the station is
down](runners.md#when-the-station-is-down) says what happens to runs that were due.

## Health checks

There are two health checks, and they answer different questions:

| Address | Answers `200` when |
| --- | --- |
| `/healthz` | The station is running. It's on the normal address, for monitors outside. |
| `/readyz` | The station is running and reaches its database. Otherwise the answer is `503`. It's only on the second port, described next. |

The container also checks itself. `docker compose ps` shows the station as `healthy` or
`unhealthy`.

## More detail on a second port

Port 9787 is for monitoring. It has `/healthz` and `/readyz`, numbers for
[Prometheus](https://prometheus.io) at `/metrics`, and Go's profiler at `/debug/pprof/`. If you
don't use Prometheus, you can skip the rest of this section.

The port asks for no password, so nobody outside should reach it. With the binary it's open to
programs on the same machine only. With Docker it's closed even there. To open it to the host,
make two changes to the station in `compose.yml`:

```yaml
services:
  station:
    environment:
      # ... the lines that are already there ...
      RUNWISP_METRICS_ADDR: ":9787"
    ports:
      # ... the line that's already there ...
      - "127.0.0.1:9787:9787"
```

Run `docker compose up -d`, then check it:

```sh
curl http://127.0.0.1:9787/readyz
```

```text
{"components":{"db":"ok"},"status":"ready"}
```

Then tell Prometheus about it. This assumes that Prometheus runs on the same machine:

```yaml
scrape_configs:
  - job_name: runwisp-station
    static_configs:
      - targets: ["127.0.0.1:9787"]
```

Two alerts are worth having. The first fires when the station is gone, the second when no
server is connected to it, which usually means a proxy or network problem:

```yaml
groups:
  - name: runwisp-station
    rules:
      - alert: StationDown
        expr: up{job="runwisp-station"} == 0
        for: 2m
      - alert: StationHasNoServers
        expr: runwisp_hub_ws_connections == 0
        for: 10m
```

For failed runs and offline servers, use [notifications](notifications.md). The metrics don't
say which task or server it was.

### Metrics

Names that end in `_total` only go up. Labels split a number, for example by how the runs ended.

| Metric | What it counts |
| --- | --- |
| `runwisp_hub_ws_connections` | Servers connected right now |
| `runwisp_runs_terminal_total` | Runs that ended, by how. Label: `end_reason` |
| `runwisp_runs_dispatched_total` | What the scheduler decided about waiting runs. Label: `decision` |
| `runwisp_http_requests_total` | Requests to the dashboard and API. Labels: `route`, `method`, `status` |
| `runwisp_http_request_duration_seconds` | How long they took, as a histogram. Labels: `route`, `method` |
| `runwisp_db_queries_total` | Database queries. Labels: `db`, `result` |
| `runwisp_hub_inbound_frames_total` | Messages from servers. Label: `type` |
| `runwisp_hub_dispatch_send_failures_total` | Commands that couldn't be sent to a server. Label: `reason` |
| `runwisp_hub_daemon_errors_total` | Commands a server refused. Label: `code` |
| `runwisp_scheduler_wake_index_size` | Organizations waiting for the scheduler. Label: `bucket` |

Some appear only after the first time something is counted. The standard `go_` and `process_`
metrics are there too.

## The station's own log

The station writes what it does to standard output. Read it with one of these:

```sh
docker compose logs -f station          # Docker Compose
sudo journalctl -fu runwisp-station     # binary
```

`RUNWISP_LOG_LEVEL=debug` makes it say more, and `RUNWISP_LOG_FORMAT=json` suits programs that
collect logs. [Set a variable](configuration.md#set-a-variable) shows where these go.

This is different from the output of your tasks, which you find on each
[run's page](runs.md).

## Update check

Every few hours the station asks `concierge.runwisp.com` for the newest release. When there's
one you don't have, the bottom of the dashboard says so. [Upgrade](backups.md#upgrade) explains
how to get it.

The question contains these values, so that the developers know what's in use:

| Field | What it is |
| --- | --- |
| `id` | A random ID made when the station first started |
| `version` | The station's version |
| `os`, `arch` | Such as `linux` and `amd64` |
| `orgs`, `users`, `runners`, `tasks` | How many there are on the station |
| `machines` | How many [machines a license would count](license-key.md#how-machines-are-counted) |

It contains no names, email addresses, host names, scripts or logs. With
`RUNWISP_LOG_LEVEL=debug` the station logs every one of these before it's sent, so you can check.

To turn it off, set `RUNWISP_CHECK_UPDATES` to `"false"`.
