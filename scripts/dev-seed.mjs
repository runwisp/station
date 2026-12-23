#!/usr/bin/env bun
// dev-seed.mjs: seed a known dev account + sample data into a running station
// (`moon run dev`, which runs this on every boot).
//
//   email:    dev@poppycake.eu
//   password: devdevdev        (the api enforces minLength 8)
//
// plus a sample org, two runners, a handful of scheduled/manual tasks, and a
// spread of fabricated execution history so the dashboard isn't blank.
//
// Fresh-DB only: if the dev account already exists the seed exits without
// touching anything, so restarting the server never disturbs what you created.
// To wipe and regenerate the sample history, run `moon run backend:dev-seed`
// (sets RUNWISP_SEED_FORCE=1).
//
// What goes where:
//   - user / org / runners / tasks -> the station's REST API (the real code
//     paths).
//   - execution history -> DELETEd + reinserted as SQL straight into the org's
//     schema, because no daemon is connected (a dispatched task would only
//     ever sit `pending`). It connects like the station, to
//     RUNWISP_DATABASE_URL.
//
// Seeded executions have no log archive, so their log viewer is empty.
//
// Runs under bun for Bun.SQL.

import {
  ulid,
  mulberry32,
  openStationDb,
  replaceExecutions,
} from "./lib/seed-db.mjs";
import {
  createApiClient,
  request,
  log,
  ok,
  fail,
  sleep,
} from "./lib/dev-api-client.mjs";

const API_BASE = process.env.RUNWISP_API_BASE ?? "http://127.0.0.1:8787";
const DATABASE_URL = process.env.RUNWISP_DATABASE_URL ?? "";
// Force a re-seed against an already-populated DB (wipes + regenerates
// execution history). Only backend:dev-seed sets this.
const FORCE = process.env.RUNWISP_SEED_FORCE === "1";

const EMAIL = "dev@poppycake.eu";
const PASSWORD = "devdevdev";
const NAME = "Dev User";
const ORG_NAME = "Poppycake Dev";

// Bounded health wait: the server may still be compiling on first boot.
const HEALTH_TRIES = Number(process.env.RUNWISP_SEED_HEALTH_TRIES ?? 60); // x 2s

const { apiCall, apiGet, apiPost } = createApiClient(API_BASE);

// --- steps -----------------------------------------------------------------
async function waitForApi() {
  log(`waiting for api ${API_BASE}/healthz`);
  for (let i = 0; i < HEALTH_TRIES; i++) {
    try {
      const res = await request("GET", `${API_BASE}/healthz`);
      if (res.status < 300) {
        ok("api is healthy");
        return;
      }
    } catch {
      // connection refused while the server boots; retry below.
    }
    await sleep(2000);
  }
  fail(
    `TIMEOUT: api not healthy after ${HEALTH_TRIES * 2}s (is the station running?)`,
  );
}

// ensureFreshUser establishes a dev session and reports whether the DB was
// empty. Returns false when the dev account already existed (login succeeded,
// the signal that this DB already holds real data) and true when it had to
// sign up (a fresh or deleted DB). Either way the session cookie is now set, so
// a forced re-seed can still proceed against an existing account.
async function ensureFreshUser() {
  log(`checking for dev user ${EMAIL}`);
  const { status } = await apiCall(
    "POST",
    "/api/v1/auth/login",
    { email: EMAIL, password: PASSWORD },
    { allowFail: true },
  );
  if (status === 200) {
    ok("dev user already exists");
    return false;
  }
  // No account yet: create it. Signup issues a session and, with email
  // verification off in dev, the user is usable immediately. The first
  // account needs the setup token `moon run dev` pins.
  await apiPost("/api/v1/auth/signup", {
    email: EMAIL,
    password: PASSWORD,
    name: NAME,
    setupToken: process.env.RUNWISP_SETUP_TOKEN,
  });
  ok(`signed up ${EMAIL}`);
  return true;
}

async function ensureOrg() {
  log(`ensuring org "${ORG_NAME}"`);
  const me = await apiGet("/api/v1/me");
  // /me carries only the active org; the rest page through /me/orgs.
  const existing =
    me.activeOrg?.name === ORG_NAME
      ? me.activeOrg
      : (await apiGet("/api/v1/me/orgs")).orgs?.find(
          (o) => o.name === ORG_NAME,
        );
  if (existing) {
    // Point the session at the existing org so org-scoped calls resolve.
    await apiPost("/api/v1/me/active-org", { orgId: existing.id });
    ok(`org exists (${existing.id})`);
    return existing.id;
  }
  const resp = await apiPost("/api/v1/orgs", { name: ORG_NAME });
  const id = resp.org?.id;
  if (!id) fail("empty orgId from create-org");
  ok(`created org (${id})`); // create-org already switches the active org
  return id;
}

async function ensureRunner(orgId, id) {
  const { runners = [] } = await apiGet(`/api/v1/orgs/${orgId}/runners`);
  if (runners.some((r) => r.id === id)) {
    ok(`runner ${id} exists`);
    return;
  }
  await apiPost(`/api/v1/orgs/${orgId}/runners`, {
    id,
    enabled: true,
  });
  ok(`created runner ${id}`);
}

// Sample tasks. `cron` empty -> manual task (no schedule). `trigger` is the
// 1-char DB code ('s' scheduled, 'm' manual) stamped onto fabricated runs.
const TASKS = [
  {
    name: "nightly-backup",
    runner: "dev",
    cron: "0 3 * * *",
    trigger: "s",
    script: 'echo "backing up"; sleep 4; echo "backup complete"',
  },
  {
    name: "hourly-sync",
    runner: "dev",
    cron: "0 * * * *",
    trigger: "s",
    script: 'echo "syncing"; sleep 2; echo "synced"',
  },
  {
    name: "health-check",
    runner: "dev",
    cron: "*/5 * * * *",
    trigger: "s",
    script: "curl -fsS http://localhost/health || exit 1",
  },
  {
    name: "manual-deploy",
    runner: "ci",
    cron: "",
    trigger: "m",
    script: 'echo "deploying"; sleep 8; echo "deployed"',
  },
  // One run per odd ending the run page has to explain (ZOO below), so
  // each can be opened in the browser.
  {
    name: "state-zoo",
    runner: "dev",
    cron: "",
    trigger: "m",
    script: 'echo "hello from the zoo"',
    zoo: true,
  },
];

// [status, end_reason, extra columns]. started: false = never started.
const ZOO = [
  ["ok", null, {}],
  ["ok", null, { queued: 12_000 }],
  ["err", null, { exit_code: 127 }],
  ["err", null, { exit_code: 127, retry: 1 }],
  ["err", null, { exit_code: 3, is_failure: 0 }],
  ["timeout", null, { exit_code: 143 }],
  ["crashed", "timeout", {}],
  ["crashed", "connection-lost", {}],
  ["err", "start-failed", { exit_code: 1 }],
  ["err", "log-overflow", { exit_code: 137 }],
  ["err", "crashed", { exit_code: 139 }],
  ["err", "unhealthy", { exit_code: 1 }],
  ["stopped", "abandoned", {}],
  ["stopped", "concurrency-limit", {}],
  ["stopped", "daemon-stopped", {}],
  ["stopped", "manual-stop", { started: false }],
  ["skip", "concurrency-limit", { started: false }],
  ["skip", "queue-limit", { started: false }],
  ["skip", "missed", { started: false }],
  ["skip", "dst-skipped", { started: false }],
  ["skip", "task-disabled", { started: false }],
  ["skip", "superseded", { started: false }],
  ["err", "dispatch-timeout", { started: false, ack_attempts: 2 }],
  ["err", "rejected", { started: false }],
  ["crashed", "abandoned", { started: false, dispatch_attempts: 30 }],
  ["ok", null, { deleted: true }],
];

async function ensureTasks(orgId) {
  log("ensuring sample tasks");
  const { tasks = [] } = await apiGet(`/api/v1/orgs/${orgId}/tasks`);
  const byName = new Map(tasks.map((t) => [t.name, t.id]));
  const specs = [];
  for (const t of TASKS) {
    const scriptDef = { type: "shell", script: t.script };
    let id = byName.get(t.name);
    if (id) {
      ok(`task ${t.name} exists (${id})`);
    } else {
      const body = {
        runnerIds: [t.runner],
        name: t.name,
        kind: "task",
        script: scriptDef,
        enabled: true,
      };
      if (t.cron) body.schedules = [{ cron: t.cron, timezone: "UTC" }];
      const resp = await apiPost(`/api/v1/orgs/${orgId}/tasks`, body);
      id = resp.tasks?.[0]?.task?.id;
      if (!id) fail(`empty taskId creating ${t.name}`);
      ok(`created task ${t.name} (${id})`);
    }
    specs.push({
      zoo: !!t.zoo,
      taskId: id,
      runner: t.runner,
      trigger: t.trigger,
      scriptJson: JSON.stringify(scriptDef),
    });
  }
  return specs;
}

// --- fabricated execution history (direct SQL into the org tables) ----------
async function seedHistory(orgId, specs) {
  log(`seeding fabricated execution history (org ${orgId})`);
  const rng = mulberry32(1337);
  const randInt = (min, max) => min + Math.floor(rng() * (max - min + 1));

  // Weighted terminal outcomes -> [status, end_reason].
  const OUTCOMES = [
    ...Array(7).fill(["ok", null]),
    ["err", null],
    ["timeout", "timeout"],
    ["crashed", "crashed"],
  ];

  const now = Date.now();
  const rows = [];
  for (const s of specs) {
    if (s.zoo) {
      rows.push(...zooRows(orgId, s, now));
      continue;
    }
    const count = randInt(6, 10);
    const runs = [];
    for (let i = 0; i < count; i++) {
      const [status, endReason] = OUTCOMES[Math.floor(rng() * OUTCOMES.length)];
      // Spread starts across the last ~6 days; runs last 1s..3m.
      const started =
        now - randInt(0, 6 * 24 * 3600) * 1000 - randInt(0, 86_400_000);
      const finished = started + randInt(1000, 180_000);
      const exitCode = status === "ok" ? 0 : [1, 2, 137][randInt(0, 2)];
      runs.push({
        org_id: orgId,
        id: ulid(started),
        task_id: s.taskId,
        runner_id: s.runner,
        status,
        started_at: started,
        finished_at: finished,
        exit_code: exitCode,
        end_reason: endReason,
        script: s.scriptJson,
        triggered_by: s.trigger,
        updated_at: finished,
      });
    }
    runs.forEach((r) => Object.assign(r, withDefaults(r)));
    // task_counter numbers a task's runs in start order, as the station would.
    runs.sort((a, b) => a.started_at - b.started_at);
    runs.forEach((r, i) => rows.push({ ...r, task_counter: i + 1 }));
  }

  const sql = openStationDb(DATABASE_URL);
  try {
    await replaceExecutions(sql, orgId, rows);
  } catch (e) {
    fail(`seeding org ${orgId}: ${e.message}`);
  } finally {
    await sql.close();
  }
  console.log(
    `inserted ${rows.length} executions across ${specs.length} tasks`,
  );
  ok("execution history seeded");
}

// Every row carries the same columns (one multi-row INSERT); the ones the
// plain history leaves out get their table defaults, and created_at (the
// queue time) the start.
function withDefaults(r) {
  return {
    created_at: r.started_at,
    deleted_at: null,
    is_failure: null,
    ack_attempts: 0,
    dispatch_attempts: 0,
    retry_attempt: 0,
    retry_of_execution_id: null,
    ...r,
  };
}

function zooRows(orgId, s, now) {
  const rows = [];
  ZOO.forEach(([status, endReason, extra], i) => {
    // Oldest first, ten minutes apart, ending about now.
    const created = now - (ZOO.length - i) * 600_000;
    const started =
      extra.started === false ? null : created + (extra.queued ?? 400);
    const finished = (started ?? created) + (started ? 5_000 + i * 3_000 : 50);
    const failing = ["err", "timeout", "crashed"].includes(status);
    rows.push(
      withDefaults({
        org_id: orgId,
        id: ulid(created),
        task_id: s.taskId,
        runner_id: s.runner,
        status,
        created_at: created,
        started_at: started,
        finished_at: finished,
        exit_code: extra.exit_code ?? (status === "ok" ? 0 : null),
        end_reason: endReason,
        script: s.scriptJson,
        triggered_by: s.trigger,
        updated_at: finished,
        is_failure:
          extra.is_failure ?? (failing ? 1 : status === "ok" ? 0 : null),
        ack_attempts: extra.ack_attempts ?? 0,
        dispatch_attempts: extra.dispatch_attempts ?? 0,
        retry_attempt: extra.retry ?? 0,
        retry_of_execution_id: extra.retry ? rows[rows.length - 1].id : null,
        deleted_at: extra.deleted ? now - 60_000 : null,
        task_counter: i + 1,
      }),
    );
  });
  return rows;
}

// --- main ------------------------------------------------------------------
// Fresh-DB only: a database that already has the dev account is left
// untouched. RUNWISP_SEED_FORCE=1 regenerates against an existing account
// (wiping execution history; see seedHistory).
await waitForApi();
const fresh = await ensureFreshUser();
if (!fresh && !FORCE) {
  ok(
    "database already seeded; leaving existing data untouched " +
      "(run the backend:dev-seed task to regenerate sample history)",
  );
  process.exit(0);
}
const orgId = await ensureOrg();
await ensureRunner(orgId, "dev");
await ensureRunner(orgId, "ci");
const specs = await ensureTasks(orgId);
await seedHistory(orgId, specs);
ok(`dev seed complete. Log in at the dash with ${EMAIL} / ${PASSWORD}`);
