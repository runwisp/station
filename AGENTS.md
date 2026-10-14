# AGENTS.md: contributing to RunWisp Station

Read this first, whether you are a person or a coding agent. It covers what is
in the repo, how to build and test it, and the rules reviews enforce.

## What this is

RunWisp Station is the control plane for [RunWisp](https://github.com/runwisp/runwisp)
daemons: dashboard, scheduling, dispatch, live logs, notifications, RBAC. It is
one Go process (`apps/backend/cmd/station`) with three modules (`api`,
`scheduler`, `hub`) that talk over an in-process event bus, and stores data
in an external Postgres (`RUNWISP_DATABASE_URL`). The Svelte dashboard
(`apps/dash`) is compiled into the binary. Daemons connect over WebSocket and upload log archives to
the station's signed-URL blob endpoint. Details: [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md).

```
apps/
  backend/            Go module: cmd/station, internal/, api/openapi.yaml, .golangci.yml
  dash/               SvelteKit dashboard (static build, served by the binary)
packages/
  station-common/     shared TS types/utils for the dashboard
  station-ui/         shared Svelte components
  typescript-config/
docs/                 user docs (built into the dashboard via apps/dash/src/lib/docs.ts),
                      plus ARCHITECTURE, DEVELOPMENT, PROTOCOL-COMPAT
scripts/              dev seed, connect-daemon, dashboard build, daemon-source helper
compose.yml           station container
Dockerfile            image build (dashboard + binary, distroless)
moon.yml, .moon/      task runner config
```

## Commands

Tasks run through [moon](https://moonrepo.dev) (`moon run ...`, or `bunx moon
run ...` after `bun install`). Setup and the dev loop are in
[docs/DEVELOPMENT.md](docs/DEVELOPMENT.md):

```sh
moon run dev-setup
moon run dev            # station + dev Postgres container on :8787, dev@poppycake.eu / devdevdev
```

Before every commit:

- **Sign off** (required): commit with `git commit -s`. The
  `Signed-off-by` line must match the author email; CI fails a PR with any
  commit missing it. Signing off accepts the DCO and the relicensing grant in
  [CONTRIBUTING.md](CONTRIBUTING.md#license-of-contributions). Agents sign off
  as the git user they commit as and never add a sign-off for someone else.
- **Backend**: `moon run backend:build backend:test backend:lint`
  (`go build`, `go test ./...`, `golangci-lint`; `backend:tools` installs the
  linter into `apps/backend/bin`).
- **Dashboard**: `bun --filter @runwisp/dash check` (expect 0 errors, 0
  warnings), then `bun --filter @runwisp/dash lint` (`prettier --check` and
  eslint).
- **Unit tests**: `bun test ./apps/dash/src ./packages` from the repo root
  (a bare `bun test` also picks up the Playwright e2e specs).
- **station-ui**: `bun --filter @runwisp/station-ui check` (expect 0 errors).
- **Formatting**: `npx prettier --write <files>` for Svelte/TS.
- **Releasing**: free Early Access keys work on a release for 90 days from its
  GitHub publish date, so publish the release the day you tag it.
- **Regenerate** after contract changes and commit the diff:
  `backend:gen-sqlc` (queries/schema), `backend:gen-openapi` or
  `dash:gen-api` (REST), `backend:gen-daemon` (daemon WS types).

## Two contracts

1. **Daemon WebSocket protocol.** Defined by the AsyncAPI spec in the daemon
   repo; Go types in `apps/backend/internal/protocol/daemon/` are generated
   from it (`backend:gen-daemon`). Subprotocol `runwisp.v1`, first spoken
   by daemon 1.12, the oldest Station supports;
   [docs/PROTOCOL-COMPAT.md](docs/PROTOCOL-COMPAT.md) governs every message
   change.
2. **REST API.** `apps/backend/api/openapi.yaml` is generated from the huma
   handlers; the dashboard's TS client (`apps/dash/src/lib/api/schema.ts`) is
   generated from it.

