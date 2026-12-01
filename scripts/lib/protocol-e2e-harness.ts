// protocol-e2e-harness.ts: what scripts/protocol-e2e.ts and its scenario
// files share: polling and assertions, the station (when the script runs it),
// daemon installs, and REST helpers bound to the test's runner.

import crypto from "node:crypto";
import { spawn, type ChildProcess } from "node:child_process";
import {
  existsSync,
  mkdirSync,
  openSync,
  rmSync,
  writeFileSync,
} from "node:fs";
import { createServer, type AddressInfo } from "node:net";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";
import { gunzipSync } from "node:zlib";
import {
  createApiClient,
  request,
  ok,
  fail,
  sleep,
} from "./dev-api-client.mjs";

export const API_BASE = process.env.RUNWISP_API_BASE ?? "http://127.0.0.1:8787";
const EMAIL = process.env.E2E_EMAIL ?? "dev@poppycake.eu";
const PASSWORD = process.env.E2E_PASSWORD ?? "devdevdev";
const STATION_CMD = process.env.E2E_STATION_CMD;

const REPO_ROOT = join(dirname(fileURLToPath(import.meta.url)), "..", "..");
const WORK_DIR = join(REPO_ROOT, "tmp", "protocol-e2e");
// Daemon data dirs go on tmpfs where there is one: SQLite's fsync per write
// holds a daemon on disk to a few dozen runs a second, too slow to ever
// outrun the station's apply (see the ack backpressure scenario).
const DAEMONS_DIR = existsSync("/dev/shm")
  ? join("/dev/shm", `runwisp-protocol-e2e-${process.pid}`)
  : join(WORK_DIR, "daemons");

export const { apiCall, apiGet, apiPost } = createApiClient(API_BASE);

// until polls fn every 500 ms until it returns a truthy value.
export async function until<T>(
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

export function expect(cond: unknown, what: string, got?: unknown) {
  if (!cond)
    fail(`${what}${got === undefined ? "" : `: got ${JSON.stringify(got)}`}`);
}

async function freePort(): Promise<string> {
  const srv = createServer();
  await new Promise<void>((r) => srv.listen(0, "127.0.0.1", r));
  const port = (srv.address() as AddressInfo).port;
  await new Promise((r) => srv.close(r));
  return String(port);
}

// --- processes -----------------------------------------------------------------
const children = new Set<ChildProcess>();
export const stopping = new Set<ChildProcess>();

export async function stopChild(child: ChildProcess) {
  stopping.add(child);
  if (child.exitCode !== null || child.signalCode !== null) return;
  const exited = new Promise((r) => child.once("exit", r));
  child.kill("SIGTERM");
  await exited;
}

// With E2E_STATION_CMD the script runs the station itself.
export let station: ChildProcess | undefined;
export async function startStation() {
  const out = openSync(join(WORK_DIR, "station.log"), "a");
  const s = spawn("sh", ["-c", `exec ${STATION_CMD}`], {
    stdio: ["ignore", out, out],
  });
  station = s;
  children.add(s);
  s.on("exit", (code, sig) => {
    children.delete(s);
    if (!stopping.has(s))
      fail(`station exited (code ${code}, signal ${sig}); see station.log`);
  });
  await until(`the station on ${API_BASE}`, async () => {
    const h = await request("GET", `${API_BASE}/healthz`).catch(() => null);
    return h && h.status < 300;
  });
}

// An install is one daemon data directory (its own install id) with its own
// runwisp.toml and port. E2E_INSTALL tells its runs apart in their logs.
export type Install = { name: string; dir: string; port: string };
export async function newInstall(
  name: string,
  toml?: string,
): Promise<Install> {
  const dir = join(DAEMONS_DIR, name);
  mkdirSync(join(dir, "data"), { recursive: true });
  if (toml) writeFileSync(join(dir, "runwisp.toml"), toml);
  return { name, dir, port: await freePort() };
}

export function startDaemon(
  inst: Install,
  bin: string,
  token: string,
): ChildProcess {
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
      join(inst.dir, "runwisp.toml"),
      "--data",
      join(inst.dir, "data"),
      "--port",
      inst.port,
    ],
    {
      stdio: ["ignore", "inherit", "inherit"],
      env: {
        ...process.env,
        RUNWISP_STATION_ALLOW_INSECURE: "true",
        RUNWISP_ALLOW: "station-defaults",
        E2E_INSTALL: inst.name,
      },
    },
  );
  children.add(child);
  child.on("exit", (code, sig) => {
    children.delete(child);
    if (!stopping.has(child))
      fail(`daemon ${inst.name} exited (code ${code}, signal ${sig})`);
  });
  return child;
}

// setup starts from a clean work dir (and the station, with E2E_STATION_CMD),
// logs in, and creates a fresh runner with a token.
export async function setup() {
  rmSync(WORK_DIR, { recursive: true, force: true });
  mkdirSync(WORK_DIR, { recursive: true });
  process.on("exit", () => {
    for (const c of children) {
      stopping.add(c);
      // A station killed outright holds its instance lease, and the next one
      // on this database waits that out.
      c.kill(c === station ? "SIGTERM" : "SIGKILL");
    }
    rmSync(DAEMONS_DIR, { recursive: true, force: true });
  });
  if (STATION_CMD) await startStation();
  const health = await request("GET", `${API_BASE}/healthz`).catch(() => null);
  if (!health || health.status >= 300)
    fail(`station not reachable at ${API_BASE}`);

  const { status } = await apiCall(
    "POST",
    "/api/v1/auth/login",
    { email: EMAIL, password: PASSWORD },
    { allowFail: true },
  );
  if (status !== 200)
    await apiPost("/api/v1/auth/signup", {
      email: EMAIL,
      password: PASSWORD,
      name: "E2E",
      setupToken: process.env.RUNWISP_SETUP_TOKEN,
    });
  const me = await apiGet("/api/v1/me");
  const org: string =
    me.activeOrg?.id ??
    (await apiPost("/api/v1/orgs", { name: "Protocol E2E" })).org.id;
  const runnerId = `e2e-${crypto.randomBytes(3).toString("hex")}`;
  await apiPost(`/api/v1/orgs/${org}/runners`, { id: runnerId, enabled: true });
  const token: string = (
    await apiPost(`/api/v1/orgs/${org}/runners/${runnerId}/tokens`, {
      expiresInDays: 1,
    })
  ).token;
  ok(`runner ${runnerId} in org ${org}`);
  return { org, runnerId, token };
}

// --- the runner's REST surface ---------------------------------------------------
export type Task = {
  id: string;
  name: string;
  runnerId: string;
  kind: string;
  manualTrigger?: boolean;
};
export type Run = {
  id: string;
  status: string;
  exitCode?: number;
  signal?: string;
  isFailure?: boolean;
  endReason?: string;
  hasStoredLog?: boolean;
};
export const terminal = new Set([
  "ok",
  "err",
  "stopped",
  "skip",
  "timeout",
  "crashed",
]);

export type Runner = ReturnType<typeof runnerApi>;
// runnerApi binds the REST calls the scenarios make to org and runnerId.
// tasks fills in once the runner's catalog synced.
export function runnerApi(org: string, runnerId: string) {
  const tasks = new Map<string, Task>();
  const task = (name: string) =>
    tasks.get(name) ?? fail(`task ${name} not synced`);
  const runnerPath = `/api/v1/orgs/${org}/runners/${runnerId}`;

  async function runnerTasks(): Promise<Task[]> {
    const { status, json } = await apiCall(
      "GET",
      `/api/v1/orgs/${org}/tasks?runnerId=${runnerId}`,
      undefined,
      { allowFail: true },
    );
    return status === 200
      ? (json.tasks ?? []).filter((t: Task) => t.runnerId === runnerId)
      : [];
  }
  async function dispatch(name: string): Promise<string> {
    const res = await apiPost(
      `${runnerPath}/tasks/${task(name).id}/dispatch`,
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
  const waitStatus = (
    name: string,
    id: string,
    want: (r: Run) => boolean,
    what: string,
  ) =>
    until(`${name} ${what}`, async () => {
      const r = await run(name, id);
      return r && want(r) ? r : null;
    });
  const finished = (name: string, id: string) =>
    waitStatus(name, id, (r) => terminal.has(r.status), "to finish");

  // storedLog reads a finished run's log back from the station's stored
  // parts: its lines and the absolute number (from 0) of the first one. The
  // archive lands a moment after the run ends: the daemon asks for its upload
  // target only once the station acked the run's update.
  async function storedLog(id: string) {
    const parts = await until(`run ${id}'s log to be stored`, async () => {
      const { status, json } = await apiCall(
        "GET",
        `${runnerPath}/runs/${id}/logs/parts`,
        undefined,
        { allowFail: true },
      );
      return status === 200 && json;
    });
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
    return {
      lines: text.split("\n").slice(0, -1),
      firstLine: parts.firstLine as number,
    };
  }
  const streamLogs = (name: string) =>
    apiCall("PATCH", `/api/v1/orgs/${org}/tasks/${task(name).id}`, {
      logStorage: "stream",
    });
  async function serviceControl(name: string, action: string) {
    const res = await apiPost(
      `/api/v1/orgs/${org}/tasks/${task(name).id}/service/control`,
      { action },
    );
    expect(
      res.results.length > 0 && res.results.every((x: any) => x.ok),
      `${name} ${action} answered ok`,
      res,
    );
  }

  type Conn = { id: string; fingerprint?: string };
  const openConns = async (): Promise<Conn[]> =>
    (await apiGet(`${runnerPath}/connections?open=true&limit=200`)).connections;
  // Every connection the runner ever opened: a reconnect adds one.
  const connectionsEver = async (): Promise<number> =>
    (await apiGet(`${runnerPath}/connections?limit=1`)).total;

  return {
    org,
    runnerId,
    runnerPath,
    tasks,
    task,
    runnerTasks,
    dispatch,
    run,
    waitStatus,
    finished,
    storedLog,
    streamLogs,
    serviceControl,
    openConns,
    connectionsEver,
  };
}
