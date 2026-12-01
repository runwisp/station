# Development

This is for contributors working on Station itself. For running and using it, see
the [docs](README.md); for how it works, [ARCHITECTURE.md](ARCHITECTURE.md);
for repo rules, [AGENTS.md](../AGENTS.md).

Tasks run through [moon](https://moonrepo.dev). It is pinned as a dev
dependency, so after `bun install` you can use `bunx moon ...`, or install moon
globally and use `moon ...`. Projects: `station` (repo root), `backend` (the Go
module), `dash` (the dashboard), and the shared `station-common` /
`station-ui` packages. `moon project <name>` lists a project's tasks.

```sh
moon run dev-setup    # once after clone; rerun when go.mod / bun.lock changes
moon run dev          # daily loop; Ctrl-C stops it
```

## Prerequisites

| Tool | Version | Why |
| --- | --- | --- |
| Go | ≥ 1.27.3 | The backend (`apps/backend`). |
| Bun | 1.4 | Pinned in the root `package.json`; installs workspaces, builds the dashboard, runs moon. |
| Node | ≥ 22.17 | Vite. |
| Podman or Docker | recent | The dev Postgres container (`scripts/dev-db.sh`) and the compose stack (`moon run up`). |
| git, openssl | recent | |

`backend:tools` installs `golangci-lint` into `apps/backend/bin/`; you don't
need it on `$PATH`.

## The dev loop

`moon run dev`:

1. builds the dashboard into the Go embed dir (`backend:build-ui`, cached on
   the dashboard sources).
2. starts the dev Postgres (`scripts/dev-db.sh`): a `postgres:18` container
   named `runwisp-station-dev-pg` on `127.0.0.1:55432`, data in the
   `runwisp-station-dev-pg` volume. Set `RUNWISP_DATABASE_URL` to use your
   own server instead.
3. runs `go run ./cmd/station` on <http://localhost:8787> with a
   dev auth secret, non-secure cookies, open signup, the setup token
   `dev-setup` and its log archives under `apps/backend/tmp/runwisp-data`.
4. seeds a dev account on an empty database: **`dev@poppycake.eu` /
   `devdevdev`**, with a sample org, two runners, a few tasks and fabricated
   runs (`scripts/dev-seed.mjs`). An existing database is left
   alone.

Useful neighbours:

```sh
moon run backend:dev-seed      # wipe + regenerate sample runs (server running)
moon run connect-daemon        # connect a real daemon with random tasks/services
moon run backend:clean         # drop build output and local log archives
podman rm -f runwisp-station-dev-pg && podman volume rm runwisp-station-dev-pg   # empty database
```

### Dashboard hot reload

The station serves a prebuilt dashboard. For hot reload, keep `moon run dev`
running and start Vite next to it:

```sh
bun --filter @runwisp/dash dev
```

Vite serves <http://localhost:5173> and proxies `/api` (including the daemon
WebSocket) to `RUNWISP_DEV_API_URL`, default `http://127.0.0.1:8787`.

### A real daemon

`moon run connect-daemon` logs in as the dev account, creates a runner and a
token, writes a `runwisp.toml` with a random mix of tasks and services, builds
the daemon from [github.com/runwisp/runwisp](https://github.com/runwisp/runwisp)
`station`, and runs it against your station until Ctrl-C. Flags go after `--`
(`--count 8`, `--token rwrun_...`, `--runner-id <id>`, `--rebuild`,
`--no-dispatch`; `RUNWISP_RUNNER_TOKEN` works like `--token`). The daemon
source comes from `RUNWISP_DIR` if set, otherwise a managed shallow clone in
`.cache/runwisp`.

### The compose stack

`moon run up` builds the station image from the checkout and starts it
(`compose.yml` plus `compose.dev.yml`),
generating `RUNWISP_AUTH_SECRET_KEY` and `RUNWISP_DB_PASSWORD` into `.env` on
first use. `moon run logs`
tails it, `moon run down` stops it. It uses the same port 8787 as `moon run
dev`, so run one at a time.

## Build, test, lint

```sh
moon run backend:build backend:test backend:lint   # go build, go test ./..., golangci-lint
bun --filter @runwisp/dash check                   # svelte-check
bun --filter @runwisp/dash lint                    # prettier --check, eslint
bun --filter @runwisp/station-ui check
bun test ./apps/dash/src ./packages                 # unit tests (bare `bun test` also runs the e2e specs)
```

Backend tests run against `RUNWISP_TEST_DATABASE_URL`, with one schema per
test. Unset, `moon run backend:test` uses the dev Postgres container's
`postgres` database; a bare `go test` needs the variable set. A migration under
`internal/db/schema` must pass `safety_test.go` (no statement that blocks
writes for long), and every org query must mention `org_id`.

A full binary with the dashboard: `moon run backend:build-ui backend:build`
writes `apps/backend/dist/station`. A container image: `podman build -t
runwisp-station .` from the repo root.

## End-to-end tests

The Playwright suite in `apps/dash/tests` runs against a live station. Every
spec signs up its own user, so start the dev loop (which already opens
signup) without the per-IP rate limits:

```sh
RUNWISP_HTTP_RATELIMIT_DISABLED=true moon run dev
bun --filter @runwisp/dash test:e2e
```

`runner-sync.spec.ts` and `runner-live.spec.ts` drive a real daemon and are
skipped unless the `runwisp` binary exists: `RUNWISP_BINARY`, else
`apps/runwisp/runwisp` in `RUNWISP_DIR`, else the one `moon run
connect-daemon` builds in `tmp/connect-daemon/runwisp`. Set `RUNWISP_E2E_DASH_URL` to test against the Vite
dev server instead.

The email specs (`auth-email.spec.ts`, and `invite-accept.spec.ts` when SMTP is
on) read the station's mail from [Mailpit](https://mailpit.axllent.org) and skip
without it. Run Mailpit (`podman run -d -p 1025:1025 -p 8025:8025
axllent/mailpit`), start the station with `RUNWISP_SMTP_HOST=127.0.0.1
RUNWISP_SMTP_PORT=1025 RUNWISP_SMTP_TLS=none RUNWISP_SMTP_FROM=station@example.com
RUNWISP_DASH_URL=http://localhost:8787`, and set
`RUNWISP_E2E_MAILPIT_URL=http://127.0.0.1:8025`. The rest of the suite needs
`RUNWISP_REQUIRE_EMAIL_VERIFICATION=false` there, since its fixture signs in
straight after signup; the signup verification spec runs only when
verification is required and skips otherwise.

## README screenshot

`moon run readme-screenshot` regenerates `docs/assets/station-overview.webp`.
It boots a throwaway station on `:8797` (a scratch `readme_screenshot`
database on the dev Postgres container, files in `tmp/readme-screenshot`),
connects four real daemons with made-up tasks, fabricates two days of runs
and captures the overview with Playwright. It builds the daemon from the daemon repo's `station` branch (cached in
`tmp/connect-daemon`, shared with `connect-daemon`) unless `RUNWISP_BINARY`
points at one that speaks `runwisp.v1`, and needs `cwebp`. Commit the new image.

## Code generation

```sh
moon run backend:gen-sqlc      # after editing internal/db/**/queries/*.sql or schema
moon run backend:gen-openapi   # after changing REST handlers -> api/openapi.yaml
moon run dash:gen-api          # gen-openapi + regenerate the dashboard's TS client
moon run backend:gen-daemon    # daemon WS types from the AsyncAPI spec
```

Commit generated diffs. `gen-daemon` reads the spec from `RUNWISP_DIR` (your
daemon checkout, when you are changing the protocol) or the managed clone of
`station`. CI fails if the committed types drift from the daemon's `station`
branch.

## Shared UI packages

`@runwisp/ui` (and `@runwisp/common`) come from the daemon repo's preview
builds, `https://pkg.pr.new/runwisp/runwisp/@runwisp/ui@<commit>`. Only pushes
to its `station` or `main` that touch `packages/ui`, `packages/common` or
`bun.lock` publish one. To upgrade, change the short commit in
`apps/dash/package.json` and `packages/station-ui/package.json`, then run
`bun install`. To iterate on them locally, `bun link` the package from a
daemon checkout:

```sh
cd <daemon checkout>/packages/ui && bun link
cd <this repo>/apps/dash && bun link @runwisp/ui     # same in packages/station-ui
```

`bun install` restores the pinned copy. Don't commit a `link:` specifier.
`bunfig.toml` pins bun's hoisted linker; svelte-check can't resolve
`@runwisp/ui`'s own dependencies with the isolated one.

## Troubleshooting

- **Port 8787 in use**: a previous server or the compose stack is still
  running. `lsof -ti tcp:8787 | xargs kill`, or `moon run down`.
- **Inspecting the database**:
  `psql postgres://station:station@127.0.0.1:55432/station` (or
  `podman exec -it runwisp-station-dev-pg psql -U station`), then `SET search_path = org;` and filter
  on `org_id`.
- **Dashboard shows a "not bundled" page**: the binary was built without
  `backend:build-ui`.
