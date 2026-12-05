#!/usr/bin/env bun
// readme-screenshot.ts: regenerate the README hero, docs/assets/station-overview.webp,
// from a throwaway station filled with made-up data.
//
//   moon run readme-screenshot
//
// What it does:
//   1. boots a fresh station on :8797 against a scratch readme_screenshot
//      database on the dev Postgres (scripts/dev-db.sh), recreated each run,
//      so it never touches your `moon run dev` database;
//   2. signs up a demo account, creates an org and four runners, and connects
//      a real daemon to each (their runwisp.toml defines the tasks), so the
//      runners show online;
//   3. fabricates two days of successful execution history as SQL, the same
//      way dev-seed.mjs does, and dispatches one long task so something is
//      running;
//   4. signs in with Playwright, captures the overview at 1440x900 @2x and
//      encodes it with cwebp.
//
// Builds the daemon from origin/station (scripts/lib/daemon-build.ts, cached
// in tmp/connect-daemon) unless RUNWISP_BINARY points at one >= 1.12.0. Needs cwebp, plus podman or docker for the dev Postgres. The moon task builds
// the dashboard first.

import { spawn, spawnSync, type ChildProcess } from "node:child_process";
import { mkdirSync, rmSync, writeFileSync } from "node:fs";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";
import { SQL } from "bun";
import { chromium } from "playwright";
import {
  createApiClient,
  request,
  log,
  ok,
  fail,
  sleep,
} from "./lib/dev-api-client.mjs";
import {
  ulid,
  mulberry32,
  openStationDb,
  replaceExecutions,
} from "./lib/seed-db.mjs";
import { buildDaemon } from "./lib/daemon-build.ts";

const REPO_ROOT = join(dirname(fileURLToPath(import.meta.url)), "..");
const WORK_DIR = join(REPO_ROOT, "tmp", "readme-screenshot");
const DATA_DIR = join(WORK_DIR, "station");
const OUT = join(REPO_ROOT, "docs", "assets", "station-overview.webp");
const PORT = 8797;
const BASE = `http://127.0.0.1:${PORT}`;
const DEV_PG = "postgres://station:station@127.0.0.1:55432";
const DATABASE_URL = `${DEV_PG}/readme_screenshot?sslmode=disable`;

const EMAIL = "alex@example.com";
const PASSWORD = "screenshot-demo";
const SETUP_TOKEN = "screenshot-setup";
const NAME = "Alex Morgan";
const ORG_NAME = "Acme Labs";

// Each runner gets its own daemon; `every` (minutes) paces the fabricated
// history, and an empty cron makes a manual task. The overview reads the newest
// 100 executions, so keep the total rate near a few runs an hour or the
// hourly chart only covers the last few hours.
type Task = {
  name: string;
  cron: string;
  every: number;
  run: string;
  secs: [number, number];
};
const FLEET: Record<string, Task[]> = {
  "web-eu-1": [
    {
      name: "rotate-logs",
      cron: "0 * * * *",
      every: 60,
      run: "echo rotated",
      secs: [2, 9],
    },
    {
      name: "warm-cache",
      cron: "30 * * * *",
      every: 60,
      run: "echo warmed",
      secs: [20, 75],
    },
  ],
  "web-eu-2": [
    {
      name: "sitemap-build",
      cron: "15 */2 * * *",
      every: 120,
      run: "echo built",
      secs: [40, 140],
    },
    {
      name: "renew-certs",
      cron: "0 5 * * *",
      every: 1440,
      run: "echo renewed",
      secs: [5, 15],
    },
  ],
  "db-primary": [
    {
      name: "pg-backup",
      cron: "0 2 * * *",
      every: 1440,
      run: "echo backed up",
      secs: [300, 520],
    },
    {
      name: "vacuum-analyze",
      cron: "45 */3 * * *",
      every: 180,
      run: "echo vacuumed",
      secs: [60, 200],
    },
    {
      name: "export-reports",
      cron: "0 7 * * *",
      every: 1440,
      run: "echo exported",
      secs: [30, 90],
    },
  ],
  "build-01": [
    {
      name: "nightly-e2e",
      cron: "0 1 * * *",
      every: 1440,
      run: "echo passed",
      secs: [600, 900],
    },
    {
      name: "prune-images",
      cron: "20 */4 * * *",
      every: 240,
      run: "echo pruned",
      secs: [10, 40],
    },
    {
      name: "deploy-api",
      cron: "",
      every: 480,
      run: "echo deploying; sleep 600; echo deployed",
      secs: [90, 180],
    },
  ],
};
const RUNNING_TASK = "deploy-api";

const DAEMON_BIN = process.env.RUNWISP_BINARY ?? buildDaemon();

const children: ChildProcess[] = [];
function cleanup() {
  // Station and daemons run detached in their own process groups (go run forks
  // the real binary), so signal the whole group.
  for (const c of children) {
    try {
      process.kill(-c.pid!, "SIGTERM");
    } catch {
      // already gone
    }
  }
}
process.on("exit", cleanup);
process.on("SIGINT", () => process.exit(130));

async function resetDatabase() {
  const res = spawnSync("sh", [join(REPO_ROOT, "scripts", "dev-db.sh")], {
    stdio: "inherit",
  });
  if (res.status !== 0) fail("dev Postgres did not start");
  const admin = new SQL(`${DEV_PG}/postgres?sslmode=disable`);
  try {
    await admin.unsafe(
      "DROP DATABASE IF EXISTS readme_screenshot WITH (FORCE)",
    );
    await admin.unsafe("CREATE DATABASE readme_screenshot");
  } finally {
    await admin.close();
  }
}

function startStation() {
  log(`booting a fresh station on ${BASE}`);
  rmSync(WORK_DIR, { recursive: true, force: true });
  mkdirSync(WORK_DIR, { recursive: true });
  children.push(
    spawn("go", ["run", "./cmd/station"], {
      cwd: join(REPO_ROOT, "apps", "backend"),
      detached: true,
      stdio: ["ignore", "ignore", "inherit"],
      env: {
        ...process.env,
        RUNWISP_HTTP_ADDR: `127.0.0.1:${PORT}`,
        RUNWISP_METRICS_ADDR: `127.0.0.1:${PORT + 1000}`,
        RUNWISP_DATA_DIR: DATA_DIR,
        RUNWISP_DATABASE_URL: DATABASE_URL,
        RUNWISP_DASH_URL: BASE,
        RUNWISP_AUTH_SECRET_KEY: "screenshot-secret-screenshot-secret-0000",
        RUNWISP_AUTH_COOKIE_SECURE: "false",
        RUNWISP_SETUP_TOKEN: SETUP_TOKEN,
        RUNWISP_CHECK_UPDATES: "false",
        RUNWISP_LOG_LEVEL: "warn",
      },
    }),
  );
}

async function waitHealthy() {
  for (let i = 0; i < 90; i++) {
    try {
      if ((await request("GET", `${BASE}/healthz`)).status < 300)
        return ok("station is up");
    } catch {
      // still booting
    }
    await sleep(2000);
  }
  fail("station did not become healthy in 180s");
}

const { apiGet, apiPost } = createApiClient(BASE);

function startDaemon(runnerId: string, token: string, port: number) {
  const dir = join(WORK_DIR, runnerId);
  mkdirSync(dir, { recursive: true });
  let toml = "";
  for (const t of FLEET[runnerId]) {
    toml += `\n[tasks.${t.name}]\n${t.cron ? `cron = "${t.cron}"\n` : ""}run = '${t.run}'\n`;
  }
  writeFileSync(join(dir, "runwisp.toml"), toml);
  children.push(
    spawn(
      DAEMON_BIN,
      [
        "station",
        "--url",
        BASE,
        "--token",
        token,
        "--no-tui",
        "--port",
        String(port),
        "--config",
        join(dir, "runwisp.toml"),
        "--data",
        join(dir, "data"),
      ],
      {
        detached: true,
        stdio: "ignore",
        env: {
          ...process.env,
          RUNWISP_STATION_ALLOW_INSECURE: "true",
          RUNWISP_ALLOW: "station-defaults",
        },
      },
    ),
  );
}

type SyncedTask = { id: string; name: string; runnerId: string };

// Daemons connect one at a time: the station runs one task sync per org and
// answers a concurrent one "busy", which the daemon only retries on reconnect.
async function buildFleet(orgId: string): Promise<SyncedTask[]> {
  let port = 9601;
  let tasks: SyncedTask[] = [];
  for (const [runnerId, specs] of Object.entries(FLEET)) {
    await apiPost(`/api/v1/orgs/${orgId}/runners`, {
      id: runnerId,
      enabled: true,
    });
    const { token } = await apiPost(
      `/api/v1/orgs/${orgId}/runners/${runnerId}/tokens`,
      { expiresInDays: 1 },
    );
    startDaemon(runnerId, token, port++);
    for (let i = 0; ; i++) {
      if (i === 30)
        fail(
          `${runnerId} did not sync its tasks in 30s (is ${DAEMON_BIN} a daemon >= 1.12.0?)`,
        );
      await sleep(1000);
      tasks = (await apiGet(`/api/v1/orgs/${orgId}/tasks`)).tasks ?? [];
      if (tasks.filter((t) => t.runnerId === runnerId).length >= specs.length)
        break;
    }
    ok(`runner ${runnerId} online, ${specs.length} tasks synced`);
  }
  return tasks;
}

async function seedHistory(orgId: string, tasks: SyncedTask[]) {
  const rng = mulberry32(42);
  const randInt = (min: number, max: number) =>
    min + Math.floor(rng() * (max - min + 1));
  const specs = new Map(
    Object.values(FLEET)
      .flat()
      .map((t) => [t.name, t]),
  );
  const now = Date.now();
  const rows: Record<string, unknown>[] = [];
  for (const task of tasks) {
    const spec = specs.get(task.name)!;
    const runs = [];
    // Back-fill two days at the task's cadence, with a little start jitter.
    for (
      let at = now - randInt(5, spec.every) * 60_000;
      at > now - 2 * 86_400_000;
      at -= spec.every * 60_000
    ) {
      const started = at + randInt(0, 20) * 1000;
      const finished = started + randInt(spec.secs[0], spec.secs[1]) * 1000;
      runs.push({
        org_id: orgId,
        id: ulid(started),
        task_id: task.id,
        runner_id: task.runnerId,
        status: "ok",
        started_at: started,
        finished_at: finished,
        exit_code: 0,
        triggered_by: spec.cron ? "s" : "m",
        updated_at: finished,
      });
    }
    runs.sort((a, b) => a.started_at - b.started_at);
    runs.forEach((r, i) => rows.push({ ...r, task_counter: i + 1 }));
  }
  const sql = openStationDb(DATABASE_URL);
  try {
    await replaceExecutions(sql, orgId, rows);
  } finally {
    await sql.close();
  }
  ok(`seeded ${rows.length} executions`);
}

async function capture() {
  log("capturing the overview");
  const browser = await chromium.launch();
  try {
    const page = await browser.newPage({
      viewport: { width: 1440, height: 900 },
      deviceScaleFactor: 2,
      colorScheme: "light",
    });
    await page.goto(`${BASE}/login`);
    await page.getByLabel(/email/i).fill(EMAIL);
    await page
      .getByLabel(/password/i)
      .first()
      .fill(PASSWORD);
    await page.keyboard.press("Enter");
    await page.waitForURL(`${BASE}/`);
    await page.getByText("All runners connected").waitFor();
    await page.waitForLoadState("networkidle");
    const png = join(WORK_DIR, "overview.png");
    await page.screenshot({ path: png });
    mkdirSync(dirname(OUT), { recursive: true });
    const res = spawnSync("cwebp", ["-quiet", "-q", "88", png, "-o", OUT], {
      stdio: "inherit",
    });
    if (res.status !== 0) fail("cwebp failed (is it installed?)");
    ok(`wrote ${OUT}`);
  } finally {
    await browser.close();
  }
}

await resetDatabase();
startStation();
await waitHealthy();
await apiPost("/api/v1/auth/signup", {
  email: EMAIL,
  password: PASSWORD,
  name: NAME,
  setupToken: SETUP_TOKEN,
});
const { org } = await apiPost("/api/v1/orgs", { name: ORG_NAME });
const tasks = await buildFleet(org.id);
await seedHistory(org.id, tasks);
const deploy = tasks.find((t) => t.name === RUNNING_TASK)!;
await apiPost(
  `/api/v1/orgs/${org.id}/runners/${deploy.runnerId}/tasks/${deploy.id}/dispatch`,
  {},
);
await sleep(3000); // let the dispatch reach the daemon and report running
await capture();
process.exit(0);
