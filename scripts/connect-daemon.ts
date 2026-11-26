#!/usr/bin/env bun
// connect-daemon.ts: connect a REAL runwisp daemon to a local `moon run dev`
// station and give it a randomly generated mix of tasks and
// services (defined in the daemon's own runwisp.toml, the way a real operator
// does it), so you can exercise the live sync/schedule/dispatch pipeline.
//
//   moon run dev               (terminal A, must already be running)
//   moon run connect-daemon    (terminal B, this script)
//
// What it does:
//   1. logs in as the dev account (dev@poppycake.eu / devdevdev), resolves the org;
//   2. either uses a runner token you pass (--token / RUNWISP_RUNNER_TOKEN) or
//      creates a fresh runner + mints a new token;
//   3. writes a runwisp.toml with a random set of tasks + services (immediate
//      echo, one-minute, hour-long, every-minute cron, multi-day service, flappy
//      service) with random names; the daemon SYNCS these up to the Station on
//      connect (the Station then drives the cron schedules); nothing is created in the
//      Station database directly;
//   4. builds the daemon from github.com/runwisp/runwisp's up-to-date
//      origin/station (in a dedicated git worktree, so your RUNWISP_DIR
//      checkout is left untouched);
//   5. starts the daemon against the station's port (:8787), which serves the
//      dashboard, the API and the daemon WebSocket. Once the daemon syncs, it
//      dispatches the echo task so you see one immediate run.
//      Ctrl-C stops the daemon.
//
// Flags (pass after `--`):
//   --token <rwrun_…>     use an existing runner token instead of minting one
//   --runner-id <id>   runner id (<=16 chars) to create in generate mode
//                      (default random `dev-xxxxxx`); ignored when --token is set
//   --count <n>        how many tasks/services to generate (default 6)
//   --rebuild          force a fresh daemon build even if a cached binary exists
//   --no-dispatch      don't auto-dispatch the echo task after connect
//
// Runtime: Bun (runs TS directly, zero deps). Needs Go on PATH. The daemon
// source comes from RUNWISP_DIR, or a managed clone at .cache/runwisp
// (scripts/lib/daemon-src.sh).

import crypto from "node:crypto";
import { spawn, spawnSync } from "node:child_process";
import { existsSync, mkdirSync, writeFileSync } from "node:fs";
import { createServer, type AddressInfo } from "node:net";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";
// Shared HTTP + cookie-jar api client (plain .mjs; Bun imports it directly).
import {
  createApiClient,
  request,
  log,
  ok,
  warn,
  fail,
  sleep,
} from "./lib/dev-api-client.mjs";

const API_BASE = process.env.RUNWISP_API_BASE ?? "http://127.0.0.1:8787";

const EMAIL = "dev@poppycake.eu";
const PASSWORD = "devdevdev";
const NAME = "Dev User";
const ORG_NAME = "Poppycake Dev";

const REPO_ROOT = join(dirname(fileURLToPath(import.meta.url)), "..");
const CACHE_DIR = join(REPO_ROOT, "tmp", "connect-daemon");
const WORKTREE = join(CACHE_DIR, "runwisp");
const BINARY = join(WORKTREE, "apps", "runwisp", "runwisp");
const TOML = join(CACHE_DIR, "runwisp.toml");
const DATA_DIR = join(CACHE_DIR, "data");

// --- args ------------------------------------------------------------------
type Args = {
  token?: string;
  runnerId?: string;
  count: number;
  rebuild: boolean;
  dispatch: boolean;
};

function parseArgs(argv: string[]): Args {
  const out: Args = { count: 6, rebuild: false, dispatch: true };
  for (let i = 0; i < argv.length; i++) {
    const a = argv[i];
    if (a === "--token") out.token = argv[++i];
    else if (a === "--runner-id") out.runnerId = argv[++i];
    else if (a === "--count") out.count = Number(argv[++i]);
    else if (a === "--rebuild") out.rebuild = true;
    else if (a === "--no-dispatch") out.dispatch = false;
    else fail(`unknown argument: ${a}`);
  }
  out.token = out.token ?? process.env.RUNWISP_RUNNER_TOKEN;
  if (!Number.isInteger(out.count) || out.count < 1)
    fail("--count must be a positive integer");
  return out;
}

// --- HTTP client (shared cookie-jar api client, bound to the api base) ------
const { apiCall, apiGet, apiPost } = createApiClient(API_BASE);

// --- steps -----------------------------------------------------------------
async function preflight() {
  try {
    const res = await request("GET", `${API_BASE}/healthz`);
    if (res.status >= 300) throw new Error(`HTTP ${res.status}`);
  } catch {
    fail(`api not reachable at ${API_BASE}; start it first with: moon run dev`);
  }
  ok(`api healthy at ${API_BASE}`);
}

async function authenticate() {
  const { status } = await apiCall(
    "POST",
    "/api/v1/auth/login",
    { email: EMAIL, password: PASSWORD },
    { allowFail: true },
  );
  if (status === 200) return ok(`logged in as ${EMAIL}`);
  // A fresh station's first account needs its setup token (RUNWISP_SETUP_TOKEN).
  await apiPost("/api/v1/auth/signup", {
    email: EMAIL,
    password: PASSWORD,
    name: NAME,
    setupToken: process.env.RUNWISP_SETUP_TOKEN,
  });
  ok(`signed up ${EMAIL}`);
}

async function resolveOrg(): Promise<string> {
  const me = await apiGet("/api/v1/me");
  // /me carries only the active org; the rest page through /me/orgs.
  const existing = me.activeOrg;
  if (existing) {
    ok(`using org ${existing.name} (${existing.id})`);
    return existing.id;
  }
  const resp = await apiPost("/api/v1/orgs", { name: ORG_NAME });
  const id = resp.org?.id;
  if (!id) fail("empty orgId from create-org");
  ok(`created org ${ORG_NAME} (${id})`);
  return id;
}

// A runner token is scoped to (org, runnerId) and minting requires the runner to
// exist, so generate mode creates the runner first. The daemon reports its own
// runner id from the token, so no --runner-id needed once a token is supplied.
async function ensureToken(orgId: string, args: Args): Promise<string> {
  if (args.token) {
    ok(`using provided runner token (${args.token.slice(0, 6)}…)`);
    return args.token;
  }
  const runnerId =
    args.runnerId ?? `dev-${crypto.randomBytes(3).toString("hex")}`;
  if (runnerId.length > 16) fail(`runner id ${runnerId} exceeds 16 chars`);
  const { status } = await apiCall(
    "POST",
    `/api/v1/orgs/${orgId}/runners`,
    { id: runnerId, enabled: true },
    { allowFail: true },
  );
  if (status >= 300 && status !== 409)
    fail(`create runner ${runnerId} -> HTTP ${status}`);
  ok(
    status === 409 ? `runner ${runnerId} exists` : `created runner ${runnerId}`,
  );
  const resp = await apiPost(
    `/api/v1/orgs/${orgId}/runners/${runnerId}/tokens`,
    { expiresInDays: 30 },
  );
  if (!resp.token) fail("empty token from mint");
  ok(`minted runner token for ${runnerId} (${resp.token.slice(0, 6)}…)`);
  return resp.token;
}

// --- random runwisp.toml generation ----------------------------------------
const ADJ = [
  "brave",
  "calm",
  "eager",
  "fuzzy",
  "jolly",
  "mellow",
  "nimble",
  "plucky",
  "quirky",
  "witty",
  "zesty",
  "cosmic",
];
const NOUN = [
  "otter",
  "falcon",
  "maple",
  "comet",
  "pixel",
  "quartz",
  "willow",
  "badger",
  "cobra",
  "ember",
  "harbor",
  "lotus",
];
const pick = (a: string[]) => a[crypto.randomInt(a.length)];
const randomName = () =>
  `${pick(ADJ)}-${pick(NOUN)}-${crypto.randomBytes(2).toString("hex")}`;

// Each archetype renders one TOML [tasks.*]/[services.*] block from a random
// name. `run` values use TOML literal strings ('…', no escaping) so the inner
// double quotes are safe; keep single quotes out of the shell bodies.
// echo:true marks the manual task dispatched once after connect.
type Archetype = (n: string) => { echo?: boolean; toml: string };
const ARCHETYPES: Archetype[] = [
  (n) => ({
    echo: true,
    toml: `[tasks.${n}]\ndescription = "immediate echo"\nrun = 'echo "hello from ${n}"'\n`,
  }),
  (n) => ({
    toml: `[tasks.${n}]\ndescription = "one-minute task"\nrun = 'echo start; sleep 60; echo done'\n`,
  }),
  (n) => ({
    toml: `[tasks.${n}]\ndescription = "hour-long task"\ntimeout = "2h"\nrun = 'echo start; sleep 3600; echo done'\n`,
  }),
  (n) => ({
    toml: `[tasks.${n}]\ndescription = "every-minute cron"\ncron = "* * * * *"\nrun = 'echo tick'\n`,
  }),
  (n) => ({
    toml: `[services.${n}]\ndescription = "multi-day service"\ninstances = 1\nrestart_backoff = "exponential"\nrun = 'while true; do echo "[${n}] alive"; sleep 3600; done'\n`,
  }),
  (n) => ({
    toml: `[services.${n}]\ndescription = "flappy service"\ninstances = 1\nrestart_delay = "2s"\nrestart_backoff = "linear"\nrun = 'echo "[${n}] short-lived"; sleep 20'\n`,
  }),
];

function writeToml(count: number): string | null {
  log(`generating runwisp.toml with ${count} random task(s)/service(s)`);
  let toml = "";
  let echoName: string | null = null;
  for (let i = 0; i < count; i++) {
    const name = randomName();
    const a = ARCHETYPES[i % ARCHETYPES.length](name);
    if (a.echo && !echoName) echoName = name;
    toml += a.toml + "\n";
    ok(`  ${a.toml.split("\n")[0]}`);
  }
  mkdirSync(CACHE_DIR, { recursive: true });
  writeFileSync(TOML, toml);
  return echoName;
}

// --- daemon build (dedicated origin/station worktree) -----------------------
function git(args: string[], cwd?: string) {
  const res = spawnSync("git", args, { cwd, stdio: "inherit" });
  if (res.status !== 0) fail(`git ${args.join(" ")} failed`);
}
// RUNWISP_DIR, or the managed clone, resolved by the shared shell helper.
function daemonSrc(): string {
  const res = spawnSync(
    "sh",
    [
      "-c",
      '. scripts/lib/daemon-src.sh && runwisp_daemon_src "$PWD" && printf %s "$RUNWISP_DIR"',
    ],
    {
      cwd: REPO_ROOT,
      stdio: ["ignore", "pipe", "inherit"],
      encoding: "utf8",
    },
  );
  if (res.status !== 0 || !res.stdout)
    fail(
      "could not resolve the runwisp daemon repo (set RUNWISP_DIR to a checkout)",
    );
  return res.stdout;
}
function buildDaemon(rebuild: boolean) {
  if (existsSync(BINARY) && !rebuild)
    return ok(
      `using cached daemon binary (${BINARY}); pass --rebuild to refresh`,
    );
  const src = daemonSrc();
  mkdirSync(CACHE_DIR, { recursive: true });
  log(
    "fetching origin/station and building the daemon (headless, no UI build)",
  );
  git(["-C", src, "fetch", "origin", "station"]);
  if (existsSync(join(WORKTREE, ".git")))
    git(["-C", WORKTREE, "checkout", "--force", "--detach", "origin/station"]);
  else
    git([
      "-C",
      src,
      "worktree",
      "add",
      "--force",
      "--detach",
      WORKTREE,
      "origin/station",
    ]);
  const build = spawnSync("bash", ["scripts/build.sh"], {
    cwd: join(WORKTREE, "apps", "runwisp"),
    stdio: "inherit",
  });
  if (build.status !== 0) fail("daemon build failed");
  ok(`built daemon (${BINARY})`);
}

// --- daemon process ---------------------------------------------------------
// The daemon also serves its own web UI, on 9477 by default, which a RunWisp
// installed on the dev machine usually holds already. Use RUNWISP_PORT when
// set, otherwise a free port.
async function daemonPort(): Promise<string> {
  if (process.env.RUNWISP_PORT) return process.env.RUNWISP_PORT;
  const srv = createServer();
  await new Promise<void>((resolve) => srv.listen(0, "127.0.0.1", resolve));
  const port = (srv.address() as AddressInfo).port;
  await new Promise((resolve) => srv.close(resolve));
  return String(port);
}

async function startDaemon(token: string) {
  mkdirSync(DATA_DIR, { recursive: true });
  const port = await daemonPort();
  log(`starting daemon (its web UI on 127.0.0.1:${port})`);
  return spawn(
    BINARY,
    [
      "station",
      "--url",
      API_BASE,
      "--token",
      token,
      "--no-tui",
      "--config",
      TOML,
      "--data",
      DATA_DIR,
      "--port",
      port,
    ],
    {
      stdio: "inherit",
      env: {
        ...process.env,
        RUNWISP_STATION_ALLOW_INSECURE: "true",
        RUNWISP_ALLOW: "station-defaults",
      },
    },
  );
}

// Wait for the daemon's TOML tasks to sync up (the echo task appears in the org),
// then dispatch it once so you see an immediate run of the full pipeline.
async function dispatchEcho(orgId: string, echoName: string) {
  for (let i = 0; i < 30; i++) {
    await sleep(1000);
    const { status, json } = await apiCall(
      "GET",
      `/api/v1/orgs/${orgId}/tasks`,
      undefined,
      { allowFail: true },
    );
    if (status !== 200) continue;
    const echo = (json.tasks ?? []).find((t: any) => t.name === echoName);
    if (!echo) continue;
    ok(`runner ${echo.runnerId} synced its tasks`);
    const { status: ds } = await apiCall(
      "POST",
      `/api/v1/orgs/${orgId}/runners/${echo.runnerId}/tasks/${echo.id}/dispatch`,
      {},
      { allowFail: true },
    );
    if (ds === 202) ok(`dispatched echo task ${echo.name} (${echo.id})`);
    else warn(`dispatch returned HTTP ${ds}`);
    return;
  }
  warn("tasks did not sync within 30s; check the daemon logs above");
}

// --- main -------------------------------------------------------------------
const args = parseArgs(process.argv.slice(2));
await preflight();
await authenticate();
const orgId = await resolveOrg();
const token = await ensureToken(orgId, args);
const echoName = writeToml(args.count);

buildDaemon(args.rebuild);
const daemon = await startDaemon(token);

if (args.dispatch && echoName) void dispatchEcho(orgId, echoName);

console.log(
  `\n\x1b[1;32mdaemon running. Dashboard: ${API_BASE} (${EMAIL} / ${PASSWORD}). Ctrl-C to stop.\x1b[0m\n`,
);

const shutdown = () => {
  daemon.kill("SIGINT");
  process.exit(0);
};
process.on("SIGINT", shutdown);
process.on("SIGTERM", shutdown);
daemon.on("exit", (code) => process.exit(code ?? 0));
