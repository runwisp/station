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

