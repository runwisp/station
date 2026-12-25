// Pictures for the pages on tasks, schedules, variables, services, runs and
// the REST API.
import { spawnSync } from "node:child_process";
import type { Page } from "playwright";
import type { Docs } from "../docs-screenshots.ts";

export async function shoot(docs: Docs) {
  const page = await docs.openPage();
  await newTask(docs, page);
  await runs(docs, page);
  await scheduling(docs, page);
  await settings(docs, page); // last on nightly-backup: leaves unsaved edits
  await inputs(docs, page);
  await service(docs, page);
  await toml(docs, page);
  await apiToken(docs, page);
}

// Wide enough for the sidebar, and no wider: a form keeps its text readable
// in the docs column.
const at = (page: Page, height: number, width = 1060) =>
  page.setViewportSize({ width, height });

/** A form section: its uppercase heading and the card under it. */
const section = (page: Page, heading: string) =>
  page
    .locator("[data-rw-heading]", { hasText: new RegExp(`^\\s*${heading}`) })
    .locator("xpath=..");

const taskId = ({ tasks }: Docs, name: string) =>
  tasks.find((t) => t.name === name)!.id;

async function openTab(page: Page, id: string, tab: string) {
  await page.goto(`/tasks/${id}`);
  await page.getByRole("tab", { name: tab }).click();
  await page.waitForTimeout(400);
}

/** Takes the focus ring and the pointer off the form. */
async function calm(page: Page) {
  await page.evaluate(() => (document.activeElement as HTMLElement)?.blur());
  await page.mouse.move(0, 0);
  await page.waitForTimeout(300);
}

/** Everything right of the sidebar, as a target for shot(). */
async function content(page: Page) {
  await page.evaluate(() => {
    document.querySelector("#shot-content")?.remove();
    const area = document.createElement("div");
    area.id = "shot-content";
    area.style.cssText = "position:fixed;inset:0 0 0 248px;visibility:hidden";
    document.body.append(area);
  });
  return page.locator("#shot-content");
}

/** The open dialog's panel; the dialog element itself fills the page. */
const panel = (page: Page) => page.locator("dialog[open] > div").nth(1);

async function openRun(docs: Docs, page: Page, task: string, line: string) {
  const id = taskId(docs, task);
  const { runs } = await docs.apiGet(`${docs.org}/runs?taskId=${id}&limit=1`);
  await page.goto(`/tasks/${id}/runs/${runs[0].id}`);
  await page.getByText(line).first().waitFor();
}

/** The script of the walkthrough in tasks.md. */
const BACKUP = `#!/bin/sh
set -eu
file=/var/backups/shop.sql.gz

echo "Dumping database shop"
sudo -u postgres pg_dump --compress=6 shop > "$file"
echo "Wrote $file ($(du -h "$file" | cut -f1))"

aws s3 cp --only-show-errors "$file" s3://acme-backups/
echo "Copied to s3://acme-backups"`;

/** The walkthrough in tasks.md: the filled form, then the run it starts. */
async function newTask(docs: Docs, page: Page) {
  const { shot, apiCall, org } = docs;
  await at(page, 1700);
  await page.goto("/tasks/new");
  const name = page.getByLabel("Name", { exact: true });
  await name.fill("nightly-backup");
  await page
    .getByLabel("Description")
    .fill("Dumps the shop database and copies it to S3");
  await page.getByRole("checkbox", { name: /db-01/ }).check();
  await calm(page);
  await shot("new-task", page, section(page, "Details"), {
    mark: [name, page.locator("label", { hasText: "db-01" })],
  });
  await page.locator(".cm-content").click();
  await page.keyboard.press("ControlOrMeta+A");
  await page.keyboard.insertText(BACKUP);
  await calm(page);
  await shot("new-task-script", page, section(page, "Script"), {
    mark: page.getByText("Without a container").locator("xpath=.."),
  });

  // The same lines, without a database to dump.
  await apiCall("PATCH", `${org}/tasks/${taskId(docs, "nightly-backup")}`, {
    concurrencyLimit: 1,
    maxRetries: 3,
    retryDelay: 60_000,
    retryBackoff: "exponential",
    script: {
      type: "shell",
      script: `echo "Dumping database shop"
sleep 2
echo "Wrote /var/backups/shop.sql.gz (1.8G)"
sleep 1
echo "Copied to s3://acme-backups"`,
    },
  });
  await docs.runTask("nightly-backup");
  await page.waitForTimeout(5000);
  await at(page, 420);
  await openRun(docs, page, "nightly-backup", "Copied to s3://acme-backups");
  await shot("run-succeeded", page, await content(page), { pad: 0 });
}

/** The Settings tab of nightly-backup, filled as tasks.md advises. */
async function settings(docs: Docs, page: Page) {
  await at(page, 2000);
  await openTab(page, taskId(docs, "nightly-backup"), "Settings");
  const limits = section(page, "Concurrency and limits");
  const minutes = (label: string) =>
    limits.getByRole("group", { name: label }).locator("input").first();
  await minutes("Timeout").fill("60");
  await minutes("Warn after").fill("20");
  const reliability = section(page, "Reliability");
  await reliability.getByText("Retry on failure").click();
  await calm(page);
  await docs.shot("task-settings", page, [limits, reliability]);
  await reliability.getByText("What counts as a failure").click();
  await reliability.getByText("Custom rules").click();
  await reliability.getByRole("button", { name: "Add pattern" }).click();
  await page.getByLabel("Output pattern").fill("^ERROR");
  await calm(page);
  await docs.shot("task-failures", page, [
    reliability.getByText("What counts as a failure"),
    reliability.getByText("Built-in rules"),
    reliability.getByText("Runner shut down"),
    reliability.getByText("Its time came round twice"),
  ]);
}

/** A failed run, and the search over all logs. */
async function runs(docs: Docs, page: Page) {
  const { shot, apiCall, org } = docs;
  // stdout and stderr are separate pipes: without the pause the error line may
  // land above the one printed before it.
  await apiCall("PATCH", `${org}/tasks/${taskId(docs, "send-invoices")}`, {
    script: {
      type: "shell",
      script: `echo "Sending 42 invoices"
echo "Connecting to smtp.example.com:587"
sleep 1
echo "error: connection refused" >&2
exit 1`,
    },
  });
  await docs.runTask("send-invoices");
  await page.waitForTimeout(4000);
  await at(page, 440);
  await openRun(docs, page, "send-invoices", "connection refused");
  await shot("run-failed", page, await content(page), { pad: 0 });

  await at(page, 520);
  await page.goto("/logs/search?q=connection+refused");
  await page.getByText("matches in").first().waitFor();
  await page.waitForTimeout(1500);
  await calm(page);
  await shot("log-search", page, await content(page), { pad: 0 });
}

/** A schedule, and the trigger chain nightly-backup -> verify-backup. */
async function scheduling(docs: Docs, page: Page) {
  await docs.apiPost(`${docs.org}/tasks`, {
    runnerIds: ["db-01"],
    name: "verify-backup",
    kind: "task",
    enabled: true,
    script: { type: "shell", script: 'echo "Restored 214 tables"' },
  });
  await at(page, 1100);
  await openTab(page, taskId(docs, "nightly-backup"), "Scheduling");
  const cron = page.getByRole("textbox").first();
  await page.getByText("Cron Schedule").waitFor();
  await docs.shot(
    "schedule",
    page,
    [
      page.getByRole("tablist"),
      page.getByRole("button", { name: "Remove schedule" }),
    ],
    { mark: cron, pad: 30 },
  );
  const triggers = page.getByText("Triggers", { exact: true });
  await triggers.click();
  await page.getByLabel("Run task").click();
  await page.getByText("db-01/verify-backup").click();
  await page.getByRole("button", { name: "Add", exact: true }).click();
  await page.waitForTimeout(800);
  await calm(page);
  await docs.shot("trigger", page, [
    triggers.locator("xpath=ancestor::*[contains(@class,'border')][1]"),
    page.getByRole("button", { name: "Add", exact: true }),
  ]);
}

/** variables.md: a variable next to a secret, a parameter, the run dialog. */
async function inputs(docs: Docs, page: Page) {
  const id = taskId(docs, "deploy-shop");
  await docs.apiCall("PATCH", `${docs.org}/tasks/${id}`, {
    env: { SHOP_URL: "https://shop.example.com" },
    secrets: { DEPLOY_TOKEN: { value: "made-up" } },
  });
  await at(page, 1700);
  await openTab(page, id, "Settings");
  await docs.shot("variables", page, section(page, "Environment"));

  await openTab(page, id, "Definition");
  await page.getByRole("button", { name: "Add parameter" }).click();
  const dialog = page.locator("dialog[open]");
  await dialog.getByLabel("Name").fill("VERSION");
  await dialog.getByLabel("Default").fill("main");
  await dialog.getByLabel("Description").fill("Git tag or branch to deploy");
  await calm(page);
  await docs.shot("add-parameter", page, panel(page));

  await at(page, 700);
  await openTab(page, id, "Runs");
  await page.getByRole("button", { name: "Run now" }).click();
  await dialog.getByLabel("VERSION").fill("1.4.2");
  await calm(page);
  await docs.shot("run-with-parameters", page, panel(page));
}

async function service(docs: Docs, page: Page) {
  const { tasks } = await docs.apiPost(`${docs.org}/tasks`, {
    runnerIds: ["web-01"],
    name: "email-worker",
    kind: "service",
    enabled: true,
    autostart: true,
    instances: 2,
    script: {
      type: "shell",
      script: `echo "Waiting for emails"
while sleep 4; do echo "Sent order confirmation"; done`,
    },
  });
  await at(page, 640);
  await page.goto(`/tasks/${tasks[0].task.id}`);
  await page.getByText("Running 2/2").waitFor({ timeout: 30_000 });
  await page.waitForTimeout(5000);
  await page.reload();
  await page.getByText("instance 2").last().waitFor();
  await page.waitForTimeout(500);
  await docs.shot("service", page, await content(page), { pad: 0 });
}

/** A task from a runwisp.toml, with one setting overridden. */
async function toml(docs: Docs, page: Page) {
  const file = `[tasks.rotate-logs]
description = "Compress yesterday's shop logs"
cron = "30 4 * * *"
timezone = "Europe/Berlin"
timeout = "10m"
run = "echo rotated"
`;
  const inDaemon = (command: string, input?: string) => {
    const engine = Bun.which("podman") ? "podman" : "docker";
    const args = ["exec", "-i", "docs-tasks-web-02", "sh", "-c", command];
    const res = spawnSync(engine, args, { input, encoding: "utf8" });
    if (res.status !== 0) throw new Error(res.stderr || res.stdout);
  };
  inDaemon("mkdir -p /etc/runwisp && cat > /etc/runwisp/runwisp.toml", file);
  inDaemon("runwisp reload");
  await page.waitForTimeout(3000);
  const { tasks } = await docs.apiGet(`${docs.org}/tasks?q=rotate-logs`);
  await docs.apiCall("PATCH", `${docs.org}/tasks/${tasks[0].id}`, {
    timeout: 20 * 60_000,
  });
  await at(page, 640, 1200);
  await openTab(page, tasks[0].id, "Settings");
  await calm(page);
  await docs.shot("toml-override", page, await content(page), { pad: 0 });
}

async function apiToken(docs: Docs, page: Page) {
  await at(page, 900);
  await page.goto("/settings/api-tokens");
  await page.getByRole("button", { name: "New token" }).click();
  const dialog = page.locator("dialog[open]");
  await dialog.getByLabel("Name").fill("GitHub Actions deploy");
  await calm(page);
  await docs.shot("api-token", page, panel(page));
}
