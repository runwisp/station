# Monitoring

## Health checks

The ops listener (`RUNWISP_METRICS_ADDR`, `127.0.0.1:9787` by default) serves:

| Endpoint | |
| --- | --- |
| `/healthz` | `200 {"status":"ok","version":"..."}` while the process is up. |
| `/readyz` | `200` when the database answers a ping within 2 seconds, otherwise `503`. |
| `/metrics` | Prometheus metrics. |
| `/debug/pprof/` | Go profiling. |

The public listener (`:8787`) also answers `/healthz`, without the version.
Keep the ops listener off the internet; nothing on it asks for credentials.
In a container, `127.0.0.1` is the container's own, so the bundled
`compose.yml` keeps it unreachable. To scrape it from the host, set
`RUNWISP_METRICS_ADDR=":9787"` and publish `127.0.0.1:9787:9787`; other
containers on the same network can reach it then too.

The container image has no shell or curl, so it checks itself with
`/station healthcheck`, which calls `/healthz` on the public listener and
exits `0` or `1`. The bundled `compose.yml` uses it.

## Metrics

Every series carries `service="station"`. Labels never contain organization,
task, run or user IDs, so cardinality stays flat however much you run.

| Metric | Type | Labels | |
| --- | --- | --- | --- |
| `runwisp_http_requests_total` | counter | `route`, `method`, `status` | HTTP requests, by route pattern. |
| `runwisp_http_request_duration_seconds` | histogram | `route`, `method` | HTTP latency. |
| `runwisp_db_queries_total` | counter | `db` (`platform`, `org`), `result` | Database queries. |
| `runwisp_runs_dispatched_total` | counter | `decision` | What the scheduler decided each time it looked at a pending run. |
| `runwisp_runs_terminal_total` | counter | `end_reason` | Runs that finished, by how they ended. |
| `runwisp_hub_ws_connections` | gauge | | Daemons connected right now. |
| `runwisp_hub_inbound_frames_total` | counter | `type` | Messages received from daemons. |
| `runwisp_hub_dispatch_send_failures_total` | counter | `reason` | Commands that couldn't be sent to a daemon. |
| `runwisp_hub_daemon_errors_total` | counter | `code` | Commands a daemon refused. |
| `runwisp_scheduler_wake_index_size` | gauge | `bucket` | Organizations waiting for a scheduler pass. |

Plus the standard Go runtime and process collectors (`go_*`, `process_*`).

A few alerts worth having:

```yaml
- alert: StationDown
  expr: up{job="runwisp-station"} == 0
  for: 2m
- alert: StationDaemonsGone
  expr: runwisp_hub_ws_connections == 0
  for: 10m
```

Failed runs and offline runners are better watched through
[notifications](notifications.md), which know the task and runner names.

## Logs

The station logs to stdout. `RUNWISP_LOG_FORMAT=json` gives one JSON object
per line for a log shipper; `text` (the default) is colored unless `NO_COLOR`
is set, which the container image does. `RUNWISP_LOG_LEVEL` takes `debug`,
`info`, `warn` or `error`.

Worth looking for:

1. `no account exists yet; open this link...` at boot: nobody has claimed the
   station yet.
2. License renewals: whose key the station runs on and until when, or why the
   license server refused it.
3. Warnings about forwarding headers from an untrusted address: see
   [Reverse proxy](reverse-proxy.md#what-the-proxy-has-to-do).

## Update check

Release builds ask `concierge.runwisp.com` for the latest Station release
every few hours, and the dashboard footer shows when a newer one is out. The
update server sets the interval, at most hourly; when it doesn't say, or the
check fails, the next one is six hours later. The request carries an
anonymous usage ping. This is the whole payload:

| Field | |
| --- | --- |
| `id` | Random ID generated on first boot, stored in the database |
| `version` | Station release, e.g. `v1.0.0` |
| `os`, `arch` | e.g. `linux`, `amd64` |
| `orgs`, `users`, `runners`, `tasks` | Totals across the station |
| `machines` | The [license machine count](administration.md#how-machines-are-counted) |

No names, emails, hostnames, task names, scripts or logs. The first check goes
out about five minutes after boot. The station says in one log line at startup
that the update check is on, and with `RUNWISP_LOG_LEVEL=debug` it logs each
payload before sending it. Without a connection nothing changes: the notice
just doesn't show.

Turn it off with `RUNWISP_CHECK_UPDATES=false`. Builds without a stamped
version (a plain `go build`) never check.
