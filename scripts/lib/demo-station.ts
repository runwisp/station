// demo-station.ts: a throwaway station with made-up data and real daemons, for
// taking screenshots (readme-screenshot.ts, docs-screenshots.ts).
//
// Each one gets its own database on the dev Postgres (scripts/dev-db.sh) and
// its own ports, so several can run at once and none touches the `moon run dev`
// data. The daemons run in containers, so task scripts stay off your machine
// and its hostname stays out of the pictures.
//
// The browser sees it as https://station.example.com, through a small TLS proxy.

import { spawn, spawnSync, type ChildProcess } from "node:child_process";
import { mkdirSync, readFileSync, rmSync } from "node:fs";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";
import { SQL } from "bun";
import { chromium, type Browser, type Locator, type Page } from "playwright";
import {
  createApiClient,
  request,
  log,
  ok,
  fail,
  sleep,
} from "./dev-api-client.mjs";
import {
  ulid,
  mulberry32,
  openStationDb,
  replaceExecutions,
} from "./seed-db.mjs";

export const REPO_ROOT = join(
  dirname(fileURLToPath(import.meta.url)),
  "..",
  "..",
);
const DEV_PG = "postgres://station:station@127.0.0.1:55432";
const DAEMON_IMAGE =
  process.env.RUNWISP_DAEMON_IMAGE ?? "docker.io/runwisp/runwisp:1.14.0";
const HOST = "station.example.com";
const SETUP_TOKEN = "screenshot-setup";
const CONTAINERS = Bun.which("podman") ? "podman" : "docker";

export const USER = {
  email: "alex@example.com",
  password: "screenshot-demo",
  name: "Alex Morgan",
};

/** A task and the past to invent for it. */
export type DemoTask = {
  name: string;
  runners: string[];
  script: string;
  /** Unset: started by hand only. */
  cron?: string;
  /** Minutes between two invented runs. Unset: no invented runs. */
  every?: number;
  /** How long an invented run took, shortest and longest. */
  secs?: [number, number];
  /** Invented runs that failed, counted back from the newest (1). */
  failed?: number[];
  /** More fields of the create-task request. */
  extra?: Record<string, unknown>;
};

type CreatedTask = { id: string; name: string; runnerId: string };

export type DemoStation = Awaited<ReturnType<typeof startDemoStation>>;

const cleanups: (() => void)[] = [];
process.on("exit", () => cleanups.forEach((f) => f()));
process.on("SIGINT", () => process.exit(130));
process.on("SIGTERM", () => process.exit(143));

export async function startDemoStation(opts: {
  /** Names the database, the work directory and the containers. */
  name: string;
  port: number;
  org: string;
  runners: string[];
  tasks: DemoTask[];
  /** Days of invented history. */
  days: number;
  env?: Record<string, string>;
  /** As it is after the first boot: no account, no organization. */
  empty?: boolean;
}) {
  const { name, port } = opts;
  const base = `http://127.0.0.1:${port}`;
  const work = join(REPO_ROOT, "tmp", name);
  const database = name.replaceAll("-", "_");
  const databaseUrl = `${DEV_PG}/${database}?sslmode=disable`;
  const { apiCall, apiGet, apiPost } = createApiClient(base);

  await requireFreePorts([port, port + 1000, port + 2000]);
  await resetDatabase(database);
  rmSync(work, { recursive: true, force: true });
  mkdirSync(work, { recursive: true });

  log(`booting a fresh station on ${base}`);
  const station: ChildProcess = spawn("go", ["run", "./cmd/station"], {
    cwd: join(REPO_ROOT, "apps", "backend"),
    // Its own process group: go run forks the real binary, and the cleanup
    // signals both.
    detached: true,
    stdio: ["ignore", "ignore", "inherit"],
    env: {
      ...process.env,
      RUNWISP_HTTP_ADDR: `127.0.0.1:${port}`,
      RUNWISP_METRICS_ADDR: `127.0.0.1:${port + 1000}`,
      RUNWISP_DATA_DIR: join(work, "station"),
      RUNWISP_DATABASE_URL: databaseUrl,
      RUNWISP_DASH_URL: `https://${HOST}`,
      RUNWISP_HTTP_TRUSTED_PROXIES: "127.0.0.1",
      RUNWISP_AUTH_SECRET_KEY: "screenshot-secret-screenshot-secret-0000",
      RUNWISP_SETUP_TOKEN: SETUP_TOKEN,
      RUNWISP_CHECK_UPDATES: "false",
      RUNWISP_LOG_LEVEL: "warn",
      ...opts.env,
    },
  });
  cleanups.push(() => {
    try {
      process.kill(-station.pid!, "SIGTERM");
    } catch {
      // already gone
    }
  });
  await waitHealthy(base);
  serveHttps(base, port + 2000, work);

  let orgId = "";
  if (!opts.empty) {
    await apiPost("/api/v1/auth/signup", { ...USER, setupToken: SETUP_TOKEN });
    orgId = (await apiPost("/api/v1/orgs", { name: opts.org })).org.id;
  }
  const org = `/api/v1/orgs/${orgId}`;

  /** Starts a daemon in a container called like the machine. */
  async function startDaemon(runner: string, machine = runner) {
    const { token } = await apiPost(`${org}/runners/${runner}/tokens`, {
      expiresInDays: 365,
    });
    const container = `${name}-${machine}`;
    spawnSync(CONTAINERS, ["rm", "-f", container], { stdio: "ignore" });
    const res = spawnSync(
      CONTAINERS,
      [
        ...["run", "-d", "--name", container, "--hostname", machine],
        ...["--network", "host"],
        ...["-e", `RUNWISP_STATION_URL=${base}`],
        ...["-e", `RUNWISP_STATION_TOKEN=${token}`],
        ...["-e", "RUNWISP_STATION_ALLOW_INSECURE=true"],
        ...["-e", "RUNWISP_ALLOW=station-defaults"],
        ...[DAEMON_IMAGE, "station", "--no-tui"],
        // Host network: every daemon needs its own port.
        ...["--port", String(nextDaemonPort++)],
      ],
      { stdio: ["ignore", "ignore", "inherit"] },
    );
    cleanups.push(() =>
      spawnSync(CONTAINERS, ["rm", "-f", "-t", "1", container], {
        stdio: "ignore",
      }),
    );
    if (res.status !== 0) fail(`daemon ${machine} did not start`);
    return container;
  }
  let nextDaemonPort = port + 3000;

  async function runnerOnline(id: string) {
    for (let i = 0; i < 30; i++) {
      const live = `${org}/runners/${id}/connections/live`;
      if ((await apiGet(live)).connections?.length)
        return ok(`runner ${id} online`);
      await sleep(500);
    }
    const logs = spawnSync(CONTAINERS, ["logs", `${name}-${id}`], {
      encoding: "utf8",
    });
    fail(`runner ${id} did not come online in 15s:
${logs.stderr}`);
  }

  for (const id of opts.runners) {
    await apiPost(`${org}/runners`, { id, enabled: true });
    await startDaemon(id);
  }
  for (const id of opts.runners) await runnerOnline(id);

  /** Creates a task; returns it once per runner. */
  async function createTask(t: DemoTask): Promise<CreatedTask[]> {
    const { tasks } = await apiPost(`${org}/tasks`, {
      runnerIds: t.runners,
      name: t.name,
      kind: "task",
      enabled: true,
      script: { type: "shell", script: t.script },
      ...(t.cron && {
        schedules: [{ cron: t.cron, timezone: "Europe/Berlin" }],
      }),
      ...t.extra,
    });
    return tasks.map((r: { task: CreatedTask }) => r.task);
  }
  const tasks: CreatedTask[] = [];
  for (const t of opts.tasks) tasks.push(...(await createTask(t)));
  await seedHistory(databaseUrl, orgId, opts, tasks);

  /** Starts a run now, for real. */
  async function runTask(taskName: string, body = {}) {
    for (const t of tasks.filter((t) => t.name === taskName))
      await apiPost(
        `${org}/runners/${t.runnerId}/tasks/${t.id}/dispatch`,
        body,
      );
  }

  let browser: Browser | undefined;
  /** A page of the dashboard, signed in as Alex unless told otherwise. */
  async function openPage({
    signedIn = true,
    width = 1200,
    height = 800,
    scale = 2,
  } = {}): Promise<Page> {
    if (!browser) {
      browser = await chromium.launch({
        args: [
          `--host-resolver-rules=MAP ${HOST}:443 127.0.0.1:${port + 2000}`,
        ],
      });
      cleanups.push(() => void browser?.close());
    }
    const page = await browser.newPage({
      baseURL: `https://${HOST}`,
      ignoreHTTPSErrors: true,
      viewport: { width, height },
      deviceScaleFactor: scale,
      colorScheme: "light",
      locale: "en-GB",
      timezoneId: "Europe/Berlin",
      reducedMotion: "reduce",
    });
    page.setDefaultTimeout(15_000);
    if (signedIn) {
      await page.goto("/login");
      await page.getByLabel(/email/i).fill(USER.email);
      await page
        .getByLabel(/password/i)
        .first()
        .fill(USER.password);
      await page.keyboard.press("Enter");
      await page.waitForURL(`https://${HOST}/`);
    }
    return page;
  }

  return {
    base,
    work,
    databaseUrl,
    orgId,
    org,
    tasks,
    apiCall,
    apiGet,
    apiPost,
    createTask,
    runTask,
    startDaemon,
    runnerOnline,
    openPage,
  };
}

// Another station answering there would get our demo data.
async function requireFreePorts(ports: number[]) {
  for (const port of ports) {
    try {
      Bun.listen({ hostname: "127.0.0.1", port, socket: { data() {} } }).stop();
    } catch {
      fail(`port ${port} is in use; stop what runs there or set PORT`);
    }
  }
}

async function resetDatabase(database: string) {
  const res = spawnSync("sh", [join(REPO_ROOT, "scripts", "dev-db.sh")], {
    stdio: "inherit",
  });
  if (res.status !== 0) fail("dev Postgres did not start");
  const admin = new SQL(`${DEV_PG}/postgres?sslmode=disable`);
  try {
    await admin.unsafe(`DROP DATABASE IF EXISTS ${database} WITH (FORCE)`);
    await admin.unsafe(`CREATE DATABASE ${database}`);
  } finally {
    await admin.close();
  }
}

async function waitHealthy(base: string) {
  for (let i = 0; i < 180; i++) {
    try {
      if ((await request("GET", `${base}/healthz`)).status < 300)
        return ok("station is up");
    } catch {
      // still booting
    }
    await sleep(1000);
  }
  fail("station did not become healthy in 180s");
}

function serveHttps(base: string, port: number, work: string) {
  const [key, cert] = [join(work, "key.pem"), join(work, "cert.pem")];
  spawnSync(
    "openssl",
    [
      ...["req", "-x509", "-newkey", "ec", "-pkeyopt"],
      ...["ec_paramgen_curve:prime256v1", "-nodes", "-days", "2"],
      ...["-subj", `/CN=${HOST}`, "-keyout", key, "-out", cert],
    ],
    { stdio: "ignore" },
  );
  const server = Bun.serve({
    hostname: "127.0.0.1",
    port,
    idleTimeout: 0, // the dashboard holds event streams open
    tls: { key: readFileSync(key), cert: readFileSync(cert) },
    async fetch(req) {
      const url = new URL(req.url);
      const headers = new Headers(req.headers);
      headers.set("Host", HOST);
      headers.set("X-Forwarded-Proto", "https");
      headers.set("X-Forwarded-Host", HOST);
      headers.set("X-Forwarded-For", "203.0.113.24");
      const res = await fetch(`${base}${url.pathname}${url.search}`, {
        method: req.method,
        headers,
        body: req.body,
        redirect: "manual",
        signal: req.signal,
        decompress: false,
      });
      return new Response(res.body, res);
    },
  });
  cleanups.push(() => void server.stop(true));
}

async function seedHistory(
  databaseUrl: string,
  orgId: string,
  { tasks: specs, days }: { tasks: DemoTask[]; days: number },
  tasks: CreatedTask[],
) {
  const rng = mulberry32(42);
  const randInt = (min: number, max: number) =>
    min + Math.floor(rng() * (max - min + 1));
  const now = Date.now();
  const rows: Record<string, unknown>[] = [];
  for (const task of tasks) {
    const spec = specs.find((s) => s.name === task.name)!;
    if (!spec.every) continue;
    const [shortest, longest] = spec.secs ?? [2, 20];
    const runs = [];
    // Back-fill at the task's cadence, with a little start jitter.
    for (
      let at = now - randInt(5, spec.every) * 60_000, n = 1;
      at > now - days * 86_400_000;
      at -= spec.every * 60_000, n++
    ) {
      const started = at + randInt(0, 20) * 1000;
      const finished = started + randInt(shortest, longest) * 1000;
      const failed = spec.failed?.includes(n) ?? false;
      runs.push({
        org_id: orgId,
        id: ulid(started),
        task_id: task.id,
        runner_id: task.runnerId,
        status: failed ? "err" : "ok",
        is_failure: failed ? 1 : 0,
        created_at: started,
        started_at: started,
        finished_at: finished,
        exit_code: failed ? 1 : 0,
        triggered_by: spec.cron ? "s" : "m",
        updated_at: finished,
      });
    }
    runs.sort((a, b) => a.started_at - b.started_at);
    runs.forEach((r, i) => rows.push({ ...r, task_counter: i + 1 }));
  }
  if (!rows.length) return;
  const sql = openStationDb(databaseUrl);
  try {
    await replaceExecutions(sql, orgId, rows);
  } finally {
    await sql.close();
  }
  ok(`seeded ${rows.length} runs`);
}

export type ShotOptions = {
  /** Draws a ring around these, for "click here". */
  mark?: Locator | Locator[];
  /** Space around a cropped target, in CSS pixels. */
  pad?: number;
};

/**
 * Writes a picture as WebP: the page's viewport, or the box around one or more
 * locators.
 */
export async function takeShot(
  page: Page,
  target: Page | Locator | Locator[],
  out: string,
  { mark = [], pad = 16 }: ShotOptions = {},
) {
  await page.waitForLoadState("networkidle").catch(() => {}); // open streams
  await page.evaluate(() => document.fonts.ready);
  const marks = await Promise.all([mark].flat().map(box));
  await page.evaluate((marks) => {
    for (const m of marks) {
      const ring = document.createElement("div");
      ring.className = "shot-ring";
      ring.style.cssText = `position:fixed;left:${m.x - 5}px;top:${m.y - 5}px;width:${m.width + 10}px;height:${m.height + 10}px;border:3px solid #e8590c;border-radius:8px;z-index:2147483647;pointer-events:none`;
      // Inside an open dialog, or the dialog covers it.
      (document.querySelector("dialog[open]") ?? document.body).append(ring);
    }
  }, marks);
  let clip;
  if (target !== page) {
    const boxes = await Promise.all([target as Locator].flat().map(box));
    const view = page.viewportSize()!;
    const x = Math.max(0, Math.min(...boxes.map((b) => b.x)) - pad);
    const y = Math.max(0, Math.min(...boxes.map((b) => b.y)) - pad);
    const right = Math.max(...boxes.map((b) => b.x + b.width)) + pad;
    const bottom = Math.max(...boxes.map((b) => b.y + b.height)) + pad;
    clip = {
      x,
      y,
      width: Math.min(view.width, right) - x,
      height: Math.min(view.height, bottom) - y,
    };
  }
  const png = await page.screenshot({ clip, caret: "hide" });
  await page.evaluate(() =>
    document.querySelectorAll(".shot-ring").forEach((r) => r.remove()),
  );
  mkdirSync(dirname(out), { recursive: true });
  const res = spawnSync("cwebp", ["-quiet", "-q", "86", "-o", out, "--", "-"], {
    input: png,
    stdio: ["pipe", "inherit", "inherit"],
  });
  if (res.status !== 0) fail("cwebp failed (is it installed?)");
  ok(`wrote ${out}`);
}

async function box(l: Locator) {
  const b = await l.first().boundingBox();
  if (!b) throw new Error(`not visible: ${l}`);
  return b;
}
