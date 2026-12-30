# Architecture

Station is one Go process plus the Postgres server named by
`RUNWISP_DATABASE_URL`. Inside the process, three modules (`api`,
`scheduler`, `hub`) talk to each other only through an in-process event bus
and a few shared in-memory stores. Log archives live on the local
filesystem. Daemons connect over WebSocket and upload their logs straight to
the station.

![The station process: api, scheduler and hub modules on an event bus and work queue, with in-memory state and a filesystem blob store. The dashboard talks REST and SSE to it, daemons connect over WebSocket and PUT log archives, and it reaches Postgres over TCP (schema platform for platform data, schema org for org data keyed by org_id).](images/architecture.svg)

`cmd/station/main.go` is wiring only: it loads config and opens the shared
providers once (event bus, in-memory state, blob store, databases).
`internal/app/stationapp` runs the three modules' composition roots
(`internal/app/{apiapp,schedulerapp,hubapp}`) behind the two listeners. The
first module to exit stops the others.

## Listeners

- Public (`RUNWISP_HTTP_ADDR`, `:8787`): the dashboard, the REST API
  (`/api/v1/...`), SSE streams, the daemon WebSocket (`/api/v1/runner/ws`)
  and the blob endpoint daemons upload logs to. The WebSocket is mounted
  ahead of the API router, so idempotency, rate limits, CSRF checks and
  session auth never see it.
- Ops (`RUNWISP_METRICS_ADDR`, `127.0.0.1:9787`): `/healthz`, `/readyz`,
  `/metrics`, `/debug/pprof/`. Org work runs under the pprof label `org`, so
  `go tool pprof -tags` splits CPU by org.

## Modules

`api` is all user-facing HTTP: auth, RBAC, CRUD, manual runs and stops, the
live log relay over SSE and signed log URLs. It also answers the hub's
runner-token checks, reconciles `runwisp.toml` task catalogs, and pushes
services' desired state to daemons. It never dispatches: a manual run is a
`cmd.execution.enqueue` on the work queue.

`scheduler` owns everything about runs once they exist: cron, dispatch,
concurrency, retries, trigger chains, timeouts, offline-runner backoff,
retention, notification delivery, licensing and the update check. An in-memory
wake index maps each org to its next wake time. The worker claims overdue orgs,
runs one idempotent pass over each (due schedules, pending runs, deadlines, due
alerts, expired trash) and parks the org at its next wake. Events move a wake
earlier; nothing polls the database. Every terminal transition goes through one
guarded `UPDATE ... WHERE status is active`, and only the writer that wins it
fires the side effects (slot release, retry, trigger, notification).

`hub` is the daemon WebSocket (subprotocol `runwisp.v1`): handshake, token
check over the bus, heartbeats, commands and their results, and acks of the
daemon's sequenced updates. It translates daemon messages into bus events
and bus commands into daemon messages, and holds the only per-connection
state. Daemon message types are generated into `internal/protocol/daemon`
and only the hub imports them; see [PROTOCOL-COMPAT.md](PROTOCOL-COMPAT.md).

## Event bus and work queue

`internal/platform/eventbus` implements the messaging ports in
`internal/core` in memory. Topics and payload structs are declared only in
`internal/msg`, and payloads are msgpack-encoded on publish
(`internal/platform/wire`), so no mutable value crosses a module boundary.

Best-effort events (fan-out, named groups, request-reply) carry execution
updates, live log lines, schedule changes and log commands. Losing one is
harmless: deadlines and the seeder reconcile. The work queue delivers at
least once, with acks and delayed redelivery, for what must not be dropped:
`cmd.execution.{enqueue,dispatch,stop,report}`,
`events.notification.*.raised`, and the runner events (`events.runner.>`)
and service commands (`cmd.service.>`) that re-declare a reconnecting
daemon's services. A queued topic still reaches its best-effort
subscribers too.

The queue is not persisted. After a crash the scheduler re-derives in-flight
work from the database: pending runs are still `pending`, and running ones
are bounded by `expected_terminal_by` and the disconnect grace. A manual run
not yet inserted, a stop not yet applied and a notification still being
retried can be lost.

## Offline runners

A run due while its runner is offline stays `pending`, and its
`dispatch_after` backs off 1m, 5m, 30m, 1h, 6h, then 24h
(`internal/services/scheduler/offlinebackoff`). When the runner reconnects,
the scheduler rewinds that runner's deferred runs and wakes the org, so the
backlog dispatches at once. After 30 deferred attempts in one outage (about
25 days) a pending run is dropped and raises `run.missed`. Each task's
`maxQueueSize` (1 unless set, 0 for no cap) caps how big the backlog can
grow; it applies to every new run, not to retries, and counts only runs that
can't start yet.

## Data

Both schemas live in one Postgres database, each with its own pool.
`platform` holds users, organizations, members, roles, sessions, invites,
API tokens, the installation row (ID, operator, license lease) and the
single-instance lease (30s TTL; a second process waits 40s, then exits).
`org` is one set of tables shared by every organization: runners, tasks,
schedules, runs and their timelines, notification settings, the inbox and
the audit log. Every org table leads its primary key, indexes and foreign
keys with `org_id`, and the org repository (`internal/db/org/repo`) scopes
every query to one org.

CPU and memory use is stored in `org` (`internal/usage` has the format,
`internal/services/api/usagemgmt` stores and reads it):

- `usage_minutes`: one row per daemon report, all its tasks in it, never
  updated and kept for 49 hours. A daemon reports every 10 minutes;
  heartbeats still write nothing.
- `usage_totals`: the same added up by hour (a row per daemon and day) and by
  day (a row per month), kept for 13 months. Four times a day the next report
  brings them up to date.
- `execution_usage`: the chart of one run, fetched from the daemon when the run
  failed or somebody opens it, and removed with the run.

An organization of up to 20 runners is always read fresh. One of more is read by
one request at a time and the answer kept in memory for up to 5 minutes, shared by
everyone who may see the same. Browsers keep the ranges over 24 hours as long.

What a daemon hasn't reported yet is asked for while somebody looks at the
last hours, and isn't stored.

Schemas are goose migrations in `internal/db/schema/{platform,org}/*.sql`,
applied at boot; queries are sqlc-generated in `internal/db/{platform,org}`.
Migrations run while another instance may still be serving, so they set
`lock_timeout = 2s` and retry, and `safety_test.go` rejects statements that
hold long locks. Multi-statement writes run in SERIALIZABLE transactions that
retry on conflicts.

Log archives are stored under `<RUNWISP_DATA_DIR>/blobs/` by
`internal/platform/fsblob`, behind HMAC-signed URLs. Log bytes reach the
station only as those uploads, as a live tail while someone watches, and as
capped search hits.

In memory (`internal/platform/memstate`): the wake index, concurrency
counters, connection registry, idempotency cache, runner-auth cache, rate
limits and notification de-duplication. All of it is rebuilt from the
database at boot or safe to lose.

The dependency rules are enforced by `depguard` and listed in
[AGENTS.md](../AGENTS.md).
