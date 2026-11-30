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
retention, notification delivery, licensing and the update check. An
in-memory wake index maps each org to its next wake time. The worker claims
overdue orgs, runs one idempotent pass over each (due schedules, pending
runs, deadlines, expired trash) and parks the org at its next wake. Events
move a wake earlier; nothing polls the database. Every terminal transition
goes through one guarded `UPDATE ... WHERE status is active`, and only the
writer that wins it fires the side effects (slot release, retry, trigger,
notification).

