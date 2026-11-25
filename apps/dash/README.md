# @runwisp/dash

The RunWisp Station dashboard: a static SvelteKit SPA (adapter-static) that talks to the station's REST API and SSE streams. The station binary embeds the build and serves it on its own port. The daemon has a separate local UI, on port 9477.

## Development

Prerequisites are in [docs/DEVELOPMENT.md](../../docs/DEVELOPMENT.md). From the repo root:

```bash
moon run dev
```

That builds the dashboard and serves it with the API on `http://localhost:8787`. For hot reload, also run:

```bash
bun --filter @runwisp/dash dev
```

Vite serves `http://localhost:5173` and proxies `/api` (REST, SSE and the runner WebSocket) to `RUNWISP_DEV_API_URL`, default `http://127.0.0.1:8787`.

## Building

`bun run build` writes `build/`, which the station build embeds. To load the build's files from another origin, such as a CDN serving a copy of `build/`, set `DASH_ASSETS_URL` (absolute, no trailing slash) at build time; the station still serves `index.html` and allows that origin in its CSP.

## Tests

`bun test` runs the unit tests. The Playwright specs in `tests/` run against the station at `http://localhost:8787`; set `RUNWISP_E2E_DASH_URL=http://localhost:5173` to test unbuilt changes through the Vite dev server.
