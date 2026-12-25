// Pictures for the "Get started" and "Servers" pages.
import { spawnSync } from "node:child_process";
import type { Page } from "playwright";
import type { Docs } from "../docs-screenshots.ts";
import { sleep } from "../lib/dev-api-client.mjs";
import { startDemoStation, USER } from "../lib/demo-station.ts";

/** Narrow, so the text stays readable in a docs column. */
const WIDTH = 1060;

export async function shoot(docs: Docs) {
  await quickStart(docs);
  await tour(docs);
  await sharedRunner(docs);
}

const BACKUP = `#!/bin/sh
set -eu

echo "Backing up /etc on $(hostname)"
tar -czf /var/tmp/etc-backup.tar.gz -C / etc
ls -lh /var/tmp/etc-backup.tar.gz`;

/** The Quick start, click by click, on a station nobody has signed up to. */
async function quickStart({ shot }: Docs) {
  const port = Number(process.env.PORT ?? 8710) + 5;
  // Stands in for ntfy.sh, so nothing leaves this machine.
  const ntfy = Bun.serve({
    hostname: "127.0.0.1",
    port: 0,
    async fetch(req) {
      const title = req.headers.get("Title") ?? "";
      console.log(`ntfy: ${new URL(req.url).pathname} ${title}`);
      console.log(await req.text());
      return Response.json({});
    },
  });
  const demo = await startDemoStation({
    name: "docs-start-fresh",
    port,
    org: "",
    runners: [],
    tasks: [],
    days: 0,
    empty: true,
    env: { RUNWISP_NOTIFY_ALLOW_PRIVATE: "true" },
  });
  const page = await demo.openPage({ signedIn: false, width: WIDTH });
  await maskMachines(page, demo.base);
  const button = (name: string | RegExp, exact = true) =>
    page.getByRole("button", { name, exact });
  const tab = (name: string) => page.getByRole("tab", { name });

  // The account and the organization.
  await page.goto("/");
  const link = page.getByLabel("Setup link or code");
  await link.fill("http://localhost:8787/signup?setup=k3VtQm8ZsR1w");
  await link.blur();
  await shot("setup-link", page, page.locator("form").locator(".."), {
    mark: [link, button("Continue")],
  });
  await page.goto("/signup?setup=screenshot-setup");
  await page.getByLabel("Full name").fill(USER.name);
  await page.getByLabel("Email").fill(USER.email);
  await page.getByLabel("Password").fill(USER.password);
  await button("Sign up").click();
  await page.getByLabel("Organization name").fill("Acme");
  await button("Create organization").click();

  // The first server.
  const first = page.getByRole("link", { name: "Connect a runner" });
  await first.waitFor();
  await page.setViewportSize({ width: WIDTH, height: 440 });
  await shot("first-overview", page, page, { mark: first });
  await first.click();
  await page.getByLabel("Runner ID").fill("db-01");
  await button("Create runner").click();
  await tab("Binary").click();
  const command = page.locator("pre").first();
  const token = /rwrun_\S+/.exec(await command.innerText())![0];
  await page.setViewportSize({ width: WIDTH, height: 900 });
  await shot(
    "connect-command",
    page,
    [
      page.getByText("Runner token", { exact: true }),
      command,
      page.getByText("Waiting for the daemon"),
    ],
    { mark: [tab("Binary"), button(/copy/i).last()] },
  );
  startDaemon(port, token);
  await page.getByText("Your runner is online").waitFor();
  const newTask = page.getByRole("link", { name: "Create your first task" });
  await shot(
    "connected",
    page,
    [
      page.getByText("Your runner is online"),
      page.getByRole("button", { name: "Connect another" }),
      newTask,
    ],
    { mark: newTask, pad: 16 },
  );

  // The first task and its run.
  await newTask.click();
  const name = page.getByLabel("Name", { exact: true });
  await name.fill("nightly-backup");
  await page.setViewportSize({ width: WIDTH, height: 1160 });
  await type(page, BACKUP);
  await name.focus();
  await shot("first-task", page, await content(page), {
    mark: [name, page.locator(".cm-editor"), button("Create task")],
    pad: 0,
  });
  await button("Create task").click();
  await button("Run now").waitFor();
  await page.setViewportSize({ width: WIDTH, height: 520 });
  await shot("run-now", page, await content(page), {
    pad: 0,
    mark: button("Run now"),
  });
  await button("Run now").click();
  await page.getByText("end of output").waitFor();
  await shot("first-run", page, await content(page), { pad: 0 });

  // The schedule.
  await page.getByRole("link", { name: /nightly-backup/ }).click();
  await page.setViewportSize({ width: WIDTH, height: 720 });
  await tab("Scheduling").click();
  await button("Add schedule").click();
  const cron = page.locator("main input").first();
  await cron.fill("0 3 * * *");
  await page.getByText("At 03:00").first().waitFor();
  await shot("add-schedule", page, await content(page), {
    pad: 0,
    mark: [tab("Scheduling"), cron, button("Save changes", false)],
  });
  await button("Save changes", false).click();
  await button("Run now").waitFor();

  // The alert: a channel, the rule, and a run that fails.
  await page.goto("/settings/notifications?tab=channels");
  await button("New channel").click();
  const dialog = page.locator("dialog[open]");
  await dialog.getByRole("button", { name: "Webhook" }).click();
  await dialog.getByRole("button", { name: "ntfy" }).click();
  await dialog.getByLabel("Name").fill("Phone");
  await dialog.getByLabel("Topic").fill("acme-alerts-7k2m9");
  await page.setViewportSize({ width: WIDTH, height: 800 });
  const create = dialog.getByRole("button", { name: "Create channel" });
  await shot("new-channel", page, [dialog.getByRole("heading"), create], {
    mark: [
      dialog.getByRole("button", { name: "ntfy" }),
      dialog.getByLabel("Topic"),
      create,
    ],
    pad: 28,
  });
  await dialog.getByLabel("Server URL").fill(`http://127.0.0.1:${ntfy.port}`);
  await create.click();
  await button("Send test").click();
  await page.getByText("Test sent to Phone").waitFor();
  await page.goto("/settings/notifications");
  await button("Actions for this rule").click();
  await page.getByRole("menuitem", { name: "Edit" }).click();
  const phone = dialog.getByLabel("Phone (ntfy)");
  await phone.check();
  await phone.blur();
  const save = dialog.getByRole("button", { name: "Save changes" });
  await shot("edit-rule", page, [dialog.getByRole("heading"), save], {
    mark: [dialog.getByText("Phone (ntfy)"), save],
    pad: 28,
  });
  await save.click();
  await page.goto("/tasks");
  await page.getByRole("link", { name: /nightly-backup/ }).click();
  await tab("Definition").click();
  await type(page, BACKUP.replace("-C / etc", "-C / nothing-here"));
  await button("Save & run").click();
  await page.getByText("end of output").waitFor();
  const bell = page.getByRole("button", { name: /notifications/i });
  await page.waitForTimeout(3000);
  await bell.click();
  await page.getByText("View all notifications").waitFor();
  await page.setViewportSize({ width: WIDTH, height: 520 });
  await shot("failed-run", page, await content(page), { pad: 0, mark: bell });

  // The same server after its crontab is imported (crontab.md).
  spawnSync("podman", [
    ...["exec", "docs-start-fresh-db-01", "sh", "-c"],
    `mkdir -p /var/spool/cron/crontabs && adduser -D deploy
     printf '%s\\n' '0 2 * * * /usr/local/bin/rotate-exports.sh' '30 6 * * MON /usr/local/bin/weekly-report.sh' > /var/spool/cron/crontabs/deploy
     runwisp import cron /var/spool/cron/crontabs/deploy --write && runwisp reload`,
  ]);
  await page.goto("/tasks");
  await page.getByText("weekly-report-deploy").waitFor();
  await shot("imported-crontab", page, await content(page), { pad: 0 });

  await page.goto("/check-ins/new");
  await page.setViewportSize({ width: WIDTH, height: 720 });
  await page
    .getByLabel("Paste from crontab -l")
    .fill(
      "0 2 * * * /usr/local/bin/rotate-exports.sh\n30 6 * * MON /usr/local/bin/weekly-report.sh",
    );
  await button("Copy").waitFor();
  await shot("crontab-check-in", page, await content(page), {
    pad: 0,
    mark: [page.getByLabel("Paste from crontab -l"), button("Copy")],
  });
}

/** One picture per screen, for the tour of the dashboard. */
async function tour(docs: Docs) {
  const { openPage, shot, org, apiCall, apiGet, base } = docs;
  const { key } = await apiGet(`${org}/ping-key`);
  for (const [name, every, exit] of [
    ["renew-certificates", "@every 12h", 0],
    ["rotate-exports", "@every 24h", 0],
    ["sync-photos", "@every 1h", 1],
  ]) {
    await apiCall("PUT", `${org}/check-ins/${name}`, { cron: every });
    await fetch(
      `${base}/ping/${key}/${name}?exit=${exit}&machine=${exit ? "nas-01" : "web-01"}`,
    );
  }
  const page = await openPage({ width: WIDTH });
  await maskMachines(page, base);
  await page.reload();
  await page.getByText("3/3 online").waitFor();
  await shot("dashboard", page, page);

  // The servers report their size and load a while after they connect.
  for (const r of ["db-01", "web-01", "web-02"])
    while (!(await apiGet(`${org}/runners/${r}/system`)).daemons?.length)
      await sleep(500);
  for (const [name, path, text, height] of [
    ["tour-runners", "/runners", "web-02", 460],
    ["tour-tasks", "/tasks", "vacuum-database", 560],
    ["tour-check-ins", "/check-ins", "sync-photos", 480],
    ["tour-runs", "/runs", "nightly-backup", 560],
  ] as const) {
    await page.setViewportSize({ width: WIDTH, height });
    await page.goto(path);
    await page.locator("main").getByText(text).first().waitFor();
    await page.waitForTimeout(500);
    await shot(name, page, page);
  }

  // One runner, one task on two runners.
  await page.setViewportSize({ width: WIDTH, height: 760 });
  await page.goto("/runners/db-01");
  const tokens = page.getByRole("button", { name: /Manage runner tokens/ });
  await tokens.waitFor();
  await page.waitForTimeout(500);
  await shot("runner-page", page, await content(page), {
    pad: 0,
    mark: tokens,
  });

  await page.setViewportSize({ width: WIDTH, height: 560 });
  await page.goto("/tasks");
  await page.getByRole("link", { name: /clear-cache/ }).click();
  const picker = page.getByRole("group", { name: "Runners" });
  await picker.waitFor();
  await page.waitForTimeout(500);
  await shot("task-on-two-runners", page, await content(page), {
    pad: 0,
    mark: picker,
  });

  await page.goto("/tasks/new");
  await page.getByLabel("Name", { exact: true }).fill("clear-cache");
  await page.setViewportSize({ width: WIDTH, height: 1700 });
  for (const r of ["db-01", "web-01", "web-02"])
    await page.getByLabel(r).setChecked(r !== "db-01");
  await page.getByLabel("web-02").blur();
  const list = page.locator("fieldset", { hasText: "Runners" }).last();
  await shot("pick-two-runners", page, list, {
    mark: [list.getByText("web-01"), list.getByText("web-02")],
    pad: 24,
  });
}

/** Two servers on one runner. */
async function sharedRunner(docs: Docs) {
  const { openPage, shot, org, apiGet, apiPost, startDaemon } = docs;
  await apiPost(`${org}/runners`, { id: "web", enabled: true });
  await startDaemon("web", "web-03");
  await startDaemon("web", "web-04");
  const live = `${org}/runners/web/connections/live`;
  while ((await apiGet(live)).connections.length < 2) await sleep(500);
  const page = await openPage({ width: WIDTH });
  await page.goto("/tasks/new?runner=web");
  await page.setViewportSize({ width: WIDTH, height: 1700 });
  const fanOut = page.getByText("Fan out");
  await fanOut.click();
  await page.waitForTimeout(500);
  await shot(
    "fan-out",
    page,
    [page.getByText("Runners", { exact: true }).last(), fanOut],
    { mark: fanOut, pad: 32 },
  );
}

/** The page without the sidebar, which would make the text too small. */
async function content(page: Page) {
  // The page reaches a little under the sidebar.
  await page.addStyleTag({ content: "aside { visibility: hidden }" });
  return [page.locator("header").first(), page.locator("main")];
}

/** Replaces the script in the editor. */
async function type(page: Page, script: string) {
  await page.locator(".cm-content").first().click();
  await page.keyboard.press("ControlOrMeta+A");
  await page.keyboard.insertText(script);
}

/** Connects db-01 with the token the dashboard showed. */
function startDaemon(port: number, token: string) {
  const name = "docs-start-fresh-db-01";
  const rm = () => spawnSync("podman", ["rm", "-f", "-t", "1", name]);
  rm();
  process.on("exit", rm);
  spawnSync("podman", [
    ...["run", "-d", "--name", name, "--hostname", "db-01"],
    ...["--network", "host"],
    ...["-e", `RUNWISP_STATION_URL=http://127.0.0.1:${port}`],
    ...["-e", `RUNWISP_STATION_TOKEN=${token}`],
    ...["-e", "RUNWISP_STATION_ALLOW_INSECURE=true"],
    ...["-e", "RUNWISP_ALLOW=station-defaults"],
    ...["docker.io/runwisp/runwisp:1.14.0", "station", "--no-tui"],
    ...["--port", String(port + 3000)],
  ]);
}

/**
 * The daemons run on this machine and report its size and load; the pictures
 * get made-up servers instead.
 */
async function maskMachines(page: Page, base: string) {
  const gb = 1024 ** 3;
  const mask = (v: unknown): unknown => {
    if (Array.isArray(v)) return v.map(mask);
    if (!v || typeof v !== "object") return v;
    const o = Object.fromEntries(
      Object.entries(v).map(([k, x]) => [k, mask(x)]),
    );
    if ("memTotal" in o) {
      const host = String(o.host);
      const n = host.charCodeAt(0) + host.charCodeAt(host.length - 1);
      const used = 2 + (n % 4);
      Object.assign(o, {
        cpuCores: 4,
        cpuUsage: 5 + (n % 17),
        memTotal: 8 * gb,
        memUsed: used * gb,
        memUsage: (used / 8) * 100,
      });
    }
    if (o.ip === "127.0.0.1") o.ip = "203.0.113.10";
    return o;
  };
  await page.route(/\/api\/v1\/orgs\/[^/]+\/runners/, async (route) => {
    const req = new URL(route.request().url());
    if (route.request().method() !== "GET") return route.continue();
    // Playwright's own fetch doesn't know station.example.com.
    const res = await route.fetch({ url: base + req.pathname + req.search });
    if (!res.headers()["content-type"]?.includes("json"))
      return route.fulfill({ response: res });
    await route.fulfill({ response: res, json: mask(await res.json()) });
  });
}
