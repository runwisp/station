#!/usr/bin/env bun
// protocol-e2e.ts: run a REAL runwisp daemon against a running station and
// walk the runwisp.v1 protocol end to end through the REST API: task sync,
// dispatch, exit codes and signals, archived and streamed logs, live log
// replay, stop, service control, and a daemon restart. Exits non-zero on the
// first broken expectation.
//
//   moon run dev                 (or any station on RUNWISP_API_BASE)
//   bun scripts/protocol-e2e.ts
//
// Env:
//   RUNWISP_API_BASE        station base URL (default http://127.0.0.1:8787)
//   E2E_EMAIL, E2E_PASSWORD account to log in as (default the dev account;
//                           signed up with RUNWISP_SETUP_TOKEN if missing)
//   RUNWISP_DAEMON_BIN      daemon binary to use; otherwise built from
//                           origin/station (scripts/lib/daemon-build.ts)

import crypto from "node:crypto";
import { spawn, type ChildProcess } from "node:child_process";
import { mkdirSync, rmSync, writeFileSync } from "node:fs";
import { createServer, type AddressInfo } from "node:net";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";
import { gunzipSync } from "node:zlib";
import {
  createApiClient,
  request,
  log,
  ok,
  fail,
  sleep,
} from "./lib/dev-api-client.mjs";
import { buildDaemon } from "./lib/daemon-build.ts";

const API_BASE = process.env.RUNWISP_API_BASE ?? "http://127.0.0.1:8787";
const EMAIL = process.env.E2E_EMAIL ?? "dev@poppycake.eu";
const PASSWORD = process.env.E2E_PASSWORD ?? "devdevdev";

const REPO_ROOT = join(dirname(fileURLToPath(import.meta.url)), "..");
const WORK_DIR = join(REPO_ROOT, "tmp", "protocol-e2e");
const TOML = join(WORK_DIR, "runwisp.toml");
const DATA_DIR = join(WORK_DIR, "data");

const LINES = 3000;
const TOML_BODY = `
[tasks.e2e-lines]
run = 'i=1; while [ $i -le ${LINES} ]; do echo "line $i"; i=$((i+1)); done'

[tasks.e2e-fail]
run = 'echo boom >&2; exit 3'

[tasks.e2e-kill]
run = 'kill -9 $$'

[tasks.e2e-sleep]
run = 'echo started; sleep 300'

[tasks.e2e-locked]
manual_trigger = false
cron = '*/5 * * * * *'
run = 'echo scheduled'

[services.e2e-svc]
run = 'while true; do echo alive; sleep 1; done'
`;

const { apiCall, apiGet, apiPost } = createApiClient(API_BASE);

// until polls fn every 500 ms until it returns a truthy value.
async function until<T>(
  what: string,
  fn: () => Promise<T | undefined | null | false>,
  timeoutMs = 60_000,
): Promise<T> {
  const deadline = Date.now() + timeoutMs;
  for (;;) {
    const v = await fn();
    if (v) return v;
    if (Date.now() > deadline) fail(`timed out waiting for ${what}`);
    await sleep(500);
  }
}

function expect(cond: unknown, what: string, got?: unknown) {
  if (!cond)
    fail(`${what}${got === undefined ? "" : `: got ${JSON.stringify(got)}`}`);
}

async function login() {
  const { status } = await apiCall(
    "POST",
    "/api/v1/auth/login",
    { email: EMAIL, password: PASSWORD },
    { allowFail: true },
  );
  if (status === 200) return;
  await apiPost("/api/v1/auth/signup", {
    email: EMAIL,
    password: PASSWORD,
    name: "E2E",
    setupToken: process.env.RUNWISP_SETUP_TOKEN,
  });
}

async function orgId(): Promise<string> {
  const me = await apiGet("/api/v1/me");
  if (me.activeOrg?.id) return me.activeOrg.id;
  return (await apiPost("/api/v1/orgs", { name: "Protocol E2E" })).org.id;
}

async function freePort(): Promise<string> {
  const srv = createServer();
  await new Promise<void>((r) => srv.listen(0, "127.0.0.1", r));
  const port = (srv.address() as AddressInfo).port;
  await new Promise((r) => srv.close(r));
  return String(port);
}

function startDaemon(bin: string, token: string, port: string): ChildProcess {
  const child = spawn(
    bin,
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
      stdio: ["ignore", "inherit", "inherit"],
      env: {
        ...process.env,
        RUNWISP_STATION_ALLOW_INSECURE: "true",
        RUNWISP_ALLOW: "station-defaults",
      },
    },
  );
  child.on("exit", (code, sig) => {
    if (!stopping.has(child))
      fail(`daemon exited unexpectedly (code ${code}, signal ${sig})`);
  });
  return child;
}
const stopping = new Set<ChildProcess>();
async function stopDaemon(child: ChildProcess) {
  stopping.add(child);
  const exited = new Promise((r) => child.once("exit", r));
  child.kill("SIGTERM");
  await exited;
}

// --- main ---------------------------------------------------------------------
const health = await request("GET", `${API_BASE}/healthz`).catch(() => null);
if (!health || health.status >= 300)
  fail(`station not reachable at ${API_BASE}`);
await login();
const org = await orgId();
const runnerId = `e2e-${crypto.randomBytes(3).toString("hex")}`;
await apiPost(`/api/v1/orgs/${org}/runners`, { id: runnerId, enabled: true });
const token = (
  await apiPost(`/api/v1/orgs/${org}/runners/${runnerId}/tokens`, {
    expiresInDays: 1,
  })
).token;
ok(`runner ${runnerId} in org ${org}`);

rmSync(WORK_DIR, { recursive: true, force: true });
mkdirSync(DATA_DIR, { recursive: true });
writeFileSync(TOML, TOML_BODY);
const bin = process.env.RUNWISP_DAEMON_BIN ?? buildDaemon();
const port = await freePort();
let daemon = startDaemon(bin, token, port);
const cleanup = () => {
  stopping.add(daemon);
  daemon.kill("SIGKILL");
};
process.on("exit", cleanup);

// 1. tasks:sync: every runwisp.toml task shows up, with what it declares.
log("tasks:sync");
type Task = {
  id: string;
  name: string;
  runnerId: string;
  kind: string;
  manualTrigger?: boolean;
};
const tasks = await until("the runner's tasks to sync", async () => {
  const { status, json } = await apiCall(
    "GET",
    `/api/v1/orgs/${org}/tasks?runnerId=${runnerId}`,
    undefined,
    { allowFail: true },
  );
  const mine: Task[] =
    status === 200
      ? (json.tasks ?? []).filter((t: Task) => t.runnerId === runnerId)
      : [];
  return mine.length === 6 ? new Map(mine.map((t) => [t.name, t])) : null;
});
const task = (name: string) =>
  tasks.get(name) ?? fail(`task ${name} not synced`);
expect(
  task("e2e-svc").kind === "service",
  "e2e-svc syncs as a service",
  task("e2e-svc").kind,
);
const detail = async (name: string): Promise<Task> =>
  (await apiGet(`/api/v1/orgs/${org}/tasks/${task(name).id}`)).task.task;
expect(
  (await detail("e2e-locked")).manualTrigger === false,
  "e2e-locked syncs manualTrigger=false",
  (await detail("e2e-locked")).manualTrigger,
);
expect(
  (await detail("e2e-lines")).manualTrigger !== false,
  "e2e-lines may be started by hand",
);
ok("6 tasks synced");

type Run = {
  id: string;
  status: string;
  exitCode?: number;
  signal?: string;
  isFailure?: boolean;
  endReason?: string;
};
const terminal = new Set([
  "ok",
  "err",
  "stopped",
  "skip",
  "timeout",
  "crashed",
]);
async function dispatch(name: string): Promise<string> {
  const res = await apiPost(
    `/api/v1/orgs/${org}/runners/${runnerId}/tasks/${task(name).id}/dispatch`,
    {},
  );
  return res.runId;
}
// run is undefined until the dispatch's async insert lands.
async function run(name: string, id: string): Promise<Run | undefined> {
  const { status, json } = await apiCall(
    "GET",
    `/api/v1/orgs/${org}/tasks/${task(name).id}/runs/${id}`,
    undefined,
    { allowFail: true },
  );
  if (status === 404) return undefined;
  expect(status === 200, `GET run ${id}`, status);
  return json.run;
}
async function waitStatus(
  name: string,
  id: string,
  want: (r: Run) => boolean,
  what: string,
  timeoutMs?: number,
) {
  return until(
    `${name} ${what}`,
    async () => {
      const r = await run(name, id);
      return r && want(r) ? r : null;
    },
    timeoutMs,
  );
}
const finished = (name: string, id: string) =>
  waitStatus(name, id, (r) => terminal.has(r.status), "to finish");

// 2. manual_trigger = false: the station refuses a manual run itself.
log("manualTrigger");
{
  const { status } = await apiCall(
    "POST",
    `/api/v1/orgs/${org}/runners/${runnerId}/tasks/${task("e2e-locked").id}/dispatch`,
    {},
    { allowFail: true },
  );
  expect(
    status >= 400 && status < 500,
    "dispatching a manual_trigger=false task is refused",
    status,
  );
  ok(`refused with HTTP ${status}`);
  // ...but its schedule still runs: the station dispatches it, the daemon
  // must not refuse that.
  const r = await until("a scheduled e2e-locked run to finish", async () => {
    const { runs } = await apiGet(
      `/api/v1/orgs/${org}/tasks/${task("e2e-locked").id}/runs`,
    );
    return (runs as Run[]).find((x) => terminal.has(x.status));
  });
  expect(r.status === "ok", "a scheduled e2e-locked run ends ok", r);
  ok("its schedule still runs");
}

// 3. A run that streams its log: exit 0, every line stored, in order.
log("dispatch + streamed log");
{
  await apiCall("PATCH", `/api/v1/orgs/${org}/tasks/${task("e2e-lines").id}`, {
    logStorage: "stream",
  });
  const id = await dispatch("e2e-lines");
  const r = await finished("e2e-lines", id);
  expect(
    r.status === "ok" && r.exitCode === 0,
    "e2e-lines ends ok with exit 0",
    r,
  );
  const parts = await apiGet(
    `/api/v1/orgs/${org}/runners/${runnerId}/runs/${id}/logs/parts`,
  );
  let text = "";
  for (const url of parts.parts) {
    const res = await fetch(new URL(url, API_BASE));
    expect(res.ok, `log part fetch ${url}`, res.status);
    const buf = new Uint8Array(await res.arrayBuffer());
    text +=
      buf[0] === 0x1f && buf[1] === 0x8b
        ? gunzipSync(buf).toString()
        : new TextDecoder().decode(buf);
  }
  const got = text
    .split("\n")
    .filter((l) => /line \d+$/.test(l))
    .map((l) => Number(l.split(" ").pop()));
  expect(
    got.length === LINES && got.every((n, i) => n === i + 1),
    `stored log holds lines 1..${LINES} in order`,
    got.length,
  );
  expect(
    parts.firstLine === 0,
    "an unrotated log starts at line 0",
    parts.firstLine,
  );
  // The archive is uploaded, so the daemon dropped its copy: a replay ends
  // at once with nothing (the spec's log:subscribe rule).
  const gone = await apiGet(
    `/api/v1/orgs/${org}/runners/${runnerId}/runs/${id}/logs?fromLine=-5&limit=5`,
  );
  expect(
    gone.final === true && gone.lines.length === 0,
    "an uploaded run's replay is empty and final",
    gone,
  );
  ok(`${LINES} lines stored`);
}

// 4. Exit code and failure verdict.
log("failing run");
{
  const id = await dispatch("e2e-fail");
  const r = await finished("e2e-fail", id);
  expect(
    r.status === "err" && r.exitCode === 3 && r.isFailure === true,
    "e2e-fail ends err, exit 3, isFailure",
    r,
  );
  ok("err, exit 3");
}

// 5. A signal kill is reported by name.
log("signal");
{
  const id = await dispatch("e2e-kill");
  const r = await finished("e2e-kill", id);
  expect(
    r.status === "err" && r.signal === "SIGKILL" && r.exitCode == null,
    "e2e-kill ends err, killed by SIGKILL, no exit code",
    r,
  );
  ok("killed by SIGKILL");
}

// 6. Stop a running run.
log("stop");
{
  const id = await dispatch("e2e-sleep");
  await waitStatus("e2e-sleep", id, (r) => r.status === "running", "to start");
  // log:subscribe straight from the runner while the run goes on.
  const tail = await until("the live tail to show the first line", async () => {
    const t = await apiGet(
      `/api/v1/orgs/${org}/runners/${runnerId}/runs/${id}/logs?fromLine=-5&limit=5`,
    );
    return t.lines.at(-1)?.text === "started" ? t : null;
  });
  expect(tail.final === false, "a running run's tail is not final", tail);
  ok("live tail read from the runner");
  const { status } = await apiCall(
    "POST",
    `/api/v1/orgs/${org}/runners/${runnerId}/runs/${id}/stop`,
    {},
    { allowFail: true },
  );
  expect(status === 202, "stop accepted", status);
  const r = await finished("e2e-sleep", id);
  expect(r.status === "stopped", "e2e-sleep ends stopped", r);
  ok("stopped");
}

// 7. Service status and control.
log("service");
{
  const svc = task("e2e-svc").id;
  const svcState = (want: string, n: number) =>
    until(`e2e-svc ${want} with ${n} running`, async () => {
      const { status, json } = await apiCall(
        "GET",
        `/api/v1/orgs/${org}/tasks/${svc}/service/status`,
        undefined,
        { allowFail: true },
      );
      return status === 200 &&
        json.status?.state === want &&
        json.status.runningInstances === n
        ? json.status
        : null;
    });
  await svcState("running", 1);
  const control = async (action: string) => {
    const res = await apiPost(
      `/api/v1/orgs/${org}/tasks/${svc}/service/control`,
      { action },
    );
    expect(
      res.results.length === 1 && res.results.every((x: any) => x.ok),
      `service ${action} answered ok`,
      res,
    );
  };
  await control("stop");
  await svcState("stopped", 0);
  await control("start");
  await svcState("running", 1);
  ok("running, stopped, running again");
}

// 8. Daemon restart: a run cut short by the shutdown still ends, the runner
// reconnects, and dispatch works again.
log("daemon restart");
{
  const id = await dispatch("e2e-sleep");
  await waitStatus("e2e-sleep", id, (r) => r.status === "running", "to start");
  await stopDaemon(daemon);
  daemon = startDaemon(bin, token, port);
  const r = await finished("e2e-sleep", id);
  expect(
    r.status === "stopped",
    "a run cut short by the daemon's shutdown ends stopped",
    r,
  );
  const again = await dispatch("e2e-fail");
  const r2 = await finished("e2e-fail", again);
  expect(r2.exitCode === 3, "dispatch works after the restart", r2);
  ok("ended stopped, reconnected, dispatched again");
}

ok("protocol e2e passed");
process.exit(0);
