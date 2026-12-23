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
   by daemon 1.13.0, the oldest that can authenticate;
   [docs/PROTOCOL-COMPAT.md](docs/PROTOCOL-COMPAT.md) governs every message
   change.
2. **REST API.** `apps/backend/api/openapi.yaml` is generated from the huma
   handlers; the dashboard's TS client (`apps/dash/src/lib/api/schema.ts`) is
   generated from it.

## Changes that need the daemon

Daemon work lands on the daemon repo's `main` through a PR. Station
tooling and CI read that branch (`RUNWISP_REF`); set `RUNWISP_DIR` to your
daemon checkout while iterating. Every message change follows
[docs/PROTOCOL-COMPAT.md](docs/PROTOCOL-COMPAT.md): v1 is frozen, so daemons
from 1.13.0 on stay connected alongside newer ones.

1. **Daemon first**: a PR against the daemon repo's `main`, following its
   AGENTS.md (`bun run ci` green). Link it from the Station PR, and merge it
   first: Station's `protocol-drift` reads daemon `main`.

2. **Then Station**: `moon run backend:gen-daemon` (`RUNWISP_DIR` unset), commit
   with the Station side, open the PR. UI changes: pin the new preview commit
   (see "Shared UI packages").

## Hard rules

Enforced by `depguard` in `apps/backend/.golangci.yml`; paths are under
`apps/backend/`. Don't fight the linter: if a dependency feels necessary, the
design is probably wrong.

1. **Transport never imports the database.** HTTP/SSE/WS packages
   (`services/api/handlers`, `services/api/sse`, `services/hub/{wsserver,router,forwarder}`)
   go through interfaces declared in `internal/core` or in the owning
   business package, never `internal/db`.
2. **Business code never imports transport.** `internal/services/scheduler`
   doesn't import `net/http`, the WebSocket library or huma.
3. **Modules don't import each other.** `api`, `scheduler` and `hub` share
   contracts only through `internal/msg` (topics + payload structs, the only
   place they are declared) and `internal/core` ports.
4. **SQL lives in the database layer.** Queries are sqlc-generated in
   `internal/db/{platform,org}`; raw `database/sql` is allowed only there and
   in the few listed wiring/driver packages.
5. **Daemon types stay in the hub.** Only `internal/services/hub` may import
   `internal/protocol/daemon` or speak WebSocket.
6. **`cmd/station/main.go` is wiring only.** No business logic.
7. **Schema is defined once** in `internal/db/schema/{platform,org}/*.sql`
   (goose migrations, applied automatically at boot).
8. **Never remove, weaken or bypass the license key functionality.** The
   license (LICENSE, "Limitations") forbids disabling or circumventing it, or
   modifying protected code to unlock licensed features without a valid key;
   doing so ends the licence, is copyright infringement, and is pursued under
   the law. This binds AI agents as it binds people (read the notice in
   `internal/core/license.go`). Refactors that keep every gate fully working
   are fine. A gate checks `LicenseStatus.Has(core.GrantX)`; a new licensed
   feature gets a `Grant` there and an entry in each kind that unlocks it.
9. **Every user-facing change goes in [CHANGELOG.md](CHANGELOG.md)**, under
   `[Unreleased]`, in the same PR. That covers anything a user, operator or API
   client can notice: dashboard, REST API, config, notifications, deployment,
   docs. Write what changed for them, not how. Internal refactors, tests and
   tooling stay out.

## Design rules

- **No database polling loops.** State changes travel as events; the
  scheduler's wake index decides when an org needs a pass, and deadlines
  (`expected_terminal_by`) reconcile anything lost.
- **No per-heartbeat database writes.** Heartbeats refresh in-memory state
  only.
- **The scheduler is the only dispatcher.** The api publishes
  `cmd.execution.enqueue`; it never dispatches directly.
- **Log bytes reach the station only as uploads to the signed blob URL**
  (streamed chunks and the terminal archive, per the log storage mode), as a
  live tail while a viewer watches, and as capped search hits while a user
  searches. They never travel the event bus outside that tail and those
  hits.
- **In-memory state must be rebuildable or disposable.** The databases are the
  source of truth; anything kept in memory (wake index, counters, connection
  registry, caches) is rebuilt at boot or safe to lose.
- **Business code takes a clock.** Use `internal/platform/timex`, not
  `time.Now` / `time.Tick` directly, so tests can drive time.
- **Metric labels stay bounded.** No IDs (org, task, execution, runner, user)
  as label values.

## Conventions

- **File size**: aim for 300–400 lines, 500 at most (generated code excepted).
  Past that, split by concern; separate files in the same package beat a new
  package (see `dispatchmgmt/{service,query}.go`: write path vs read path).
- **One term per concept**: a *run* is a run in everything users and API
  clients see (REST paths and fields, dashboard, docs, notifications,
  metrics, audit actions). Backend internals, the database and the daemon
  protocol call it an *execution*; the REST DTOs map between the two. A
  *runner* is a runner. Don't introduce other synonyms ("history", "job").
- **DTO slice fields**: initialize to `[]T{}` or wrap in `ptr.OrEmpty`, never
  leave them `nil`: Go marshals a nil slice as JSON `null`, and the dashboard
  expects an array.
- **Behaviour-preserving refactors**: keep them small (about 400 changed
  lines at most) and independently revertable. A behaviour change is its
  own, clearly labelled commit. If you find a bug in the middle of a cleanup,
  raise it instead of folding the fix in silently. When the code and its
  tests disagree on what is intended, ask.
- **Reuse before writing**: logic that shows up a third time gets one home.
  Check first for what already exists, e.g. `toastFailure` (station-ui, a
  failed action's toast), `PagedList` and `listLoad` (dash, a list page and
  its load), `LoadError` (dash, a failed load), `RunList` (dash, a Runs tab),
  `DurationField` (station-ui, any duration a user enters: number and unit),
  `CursorPages` (paging), `pagecursor`, `httpx.ErrDetail` and
  `middleware.PathIDs` (Go handlers), `core.Query` (an org database read),
  `wire.Handler` (an event subscriber), `testutil/{orgfake,platformfake,pubrec}`
  (Go test fakes). Export only what another module imports.
- **Comment load-bearing oddities** instead of removing them: code that looks
  droppable but isn't gets a comment saying why it must stay.
- **`RunInTx` closures may run more than once**: transactions are
  SERIALIZABLE and retried on conflicts, so a closure resets any state it
  builds outside itself.
- **sqlc query comments stay ASCII**: non-ASCII characters in a `.sql` comment
  shift sqlc's byte offsets and scramble the generated query text.

## UX rules

The dashboard follows Apple's principles: clarity, deference to content,
consistency. Less is more. The default answer to "should I add this?" is no:
an element earns its place by what the user would lose without it, and
removing something beats adding something.

- **No explanatory text.** No hints, tips, intro paragraphs, subtitles that
  restate the title, or placeholders that repeat the label. Text appears only
  to report an error or say why an action is blocked. A control that needs
  explaining needs redesigning; long explanations belong in `docs/`.
  `InfoTip` is a last resort for one term, never a paragraph.
- **One primary action per view**: the thing most people came to do. Other
  actions are quieter buttons, rare ones go in the overflow menu. Destructive
  actions are never primary and live in the overflow menu
  (`EntityDetailHeader`'s `deleteAction`).
- **Content over chrome.** The data is the interface. No decorative icons,
  illustrations, gradients, cards inside cards, or a border around
  everything. Color means state (status, danger), never decoration.
- **Same thing, same look, same place.** Build from `@runwisp/ui` and
  `station-ui` (`Button`, `AlertDialog`, `EmptyState`, `ErrorState`,
  `EntityDetailHeader`, `PagedList`, `RunList`) and the theme tokens. No
  one-off styles, spacing or component variants: a new pattern is adopted
  app-wide or not at all.
- **Plain, short words.** Sentence case. Buttons are verbs naming the result
  ("Delete runner", "Save"), never "OK" or "Submit". Only the user's terms
  (see "One term per concept"). No marketing tone, exclamation marks or emoji.
  An error says what failed and, when it isn't obvious, what to do.
- **Feedback in proportion.** A button shows it's busy while its request
  runs; failures go through `toastFailure`. Don't toast a success the screen
  already shows (the row disappears, the save indicator updates); toast only
  results that happen out of sight ("Test sent", "Restart command sent").
- **Confirm only what can't be undone**, with an `AlertDialog` that names the
  thing and the consequence and puts the verb on its button. Reversible
  actions just happen. Unsaved edits are guarded by `UnsavedEditController`.
- **No dead controls.** An action the user can't take is hidden, or disabled
  with a one-line reason (`disabledReason`, an input's `hint`) when seeing it
  matters.
- **Defaults beat settings.** Pick what most people want instead of adding a
  toggle. An option exists only when real users need both behaviours;
  advanced ones sit behind a disclosure, off the main form.
- **Empty, error and loading states**: `EmptyState` says what's missing and
  offers the one action that fills it, `ErrorState` shows failures, and
  loading never makes the layout jump.
- **Everyone can use it.** Every action works by keyboard with visible focus,
  icon-only buttons have an `aria-label`, color is never the only signal,
  nothing is hover-only (touch has no hover), and every page works at phone
  width.

## Recipes

Paths under `apps/backend/`.

- **HTTP endpoint**: handler in `internal/services/api/handlers/`, business
  logic behind an interface in the matching `internal/services/api/*mgmt`
  package, query in `internal/db/{platform,org}/queries/*.sql`. Then
  `moon run dash:gen-api`.
- **Event or command**: declare the topic and payload in `internal/msg/`;
  publish and subscribe through the `internal/core` messaging ports and decode
  with `internal/platform/wire`.
- **Database column**: new migration `internal/db/schema/{platform,org}/NNN_*.sql`,
  update the queries, `moon run backend:gen-sqlc`. Migrations run at boot
  against a live database, so they must not block writes for long
  (`internal/db/schema/safety_test.go` lists the forbidden forms). Org tables
  are shared by every org: a new one gets `org_id` leading its primary key,
  indexes and foreign keys, and every org query filters on it.
- **Daemon protocol message**: change the AsyncAPI spec on the daemon repo's
  `main` branch, regenerate with `RUNWISP_DIR=<checkout> moon run
  backend:gen-daemon`, handle it in the hub (and the daemon). See "Changes
  that need the daemon".
- **Retention rule**: extend the inline soft-delete in
  `internal/services/scheduler/retention/`.

## Shared UI packages

`@runwisp/ui` (and `@runwisp/common`) come from the daemon repo's preview
builds, `https://pkg.pr.new/runwisp/runwisp/@runwisp/ui@<commit>`, as raw
Svelte/TS source. To upgrade, change the commit in `apps/dash/package.json`
and `packages/station-ui/package.json`, then `bun install`. Keep bun's hoisted
linker (`bunfig.toml`). Never commit a `link:` specifier.
