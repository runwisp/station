// Pictures for notifications, check-ins, people and self-hosting.
import type { Page } from "playwright";
import type { Docs } from "../docs-screenshots.ts";
import { USER } from "../lib/demo-station.ts";
import { openStationDb } from "../lib/seed-db.mjs";

export async function shoot(docs: Docs) {
  const page = await docs.openPage();
  await page.context().grantPermissions(["clipboard-read", "clipboard-write"]);
  await bell(docs, page);
  await checkIns(docs, page);
  await slack(docs, page);
  await webhook(docs, page);
  await moreRules(docs, page);
  await invite(docs, page);
  await twoFactor(docs, page);
  await license(docs, page);
}

const at = (page: Page, height: number, width = 1200) =>
  page.setViewportSize({ width, height });

/** What a failed run does before anything is set up. */
async function bell({ shot }: Docs, page: Page) {
  await page.goto("/tasks");
  await page.getByText("vacuum-database").first().waitFor();
  const bell = page.getByRole("button", { name: /notifications/i });
  await bell.click();
  const all = page.getByText("View all notifications");
  await all.waitFor();
  await at(page, 460);
  await page.waitForTimeout(500);
  await shot(
    "bell",
    page,
    [
      page.getByText("Alex Morgan").first(),
      page.getByText("All runners").first(),
      page.getByRole("link", { name: /send-invoices/ }).last(),
    ],
    { mark: bell, pad: 24 },
  );
}

/** The walkthrough in notifications.md: channel, test, rule. */
async function slack({ shot }: Docs, page: Page) {
  await at(page, 900);
  await page.goto("/settings/notifications?tab=channels");
  await page.getByRole("button", { name: "New channel" }).click();
  const dialog = page.locator("dialog[open]");
  await dialog.getByRole("button", { name: "Webhook" }).click();
  await dialog.getByRole("button", { name: "Slack" }).click();
  await dialog.getByLabel("Name").fill("Slack #ops");
  const url = dialog.getByLabel("Incoming webhook URL");
  await url.fill("https://hooks.slack.com/services/T000/B000/made-up");
  const create = dialog.getByRole("button", { name: "Create channel" });
  await shot(
    "slack-channel",
    page,
    [dialog.getByText("New channel"), dialog.locator("form"), create],
    {
      mark: [dialog.getByRole("button", { name: "Slack" }), url, create],
      pad: 24,
    },
  );
  await create.click();
  const test = page.getByRole("button", { name: "Send test" });
  await test.waitFor();
  await at(page, 420);
  await page.waitForTimeout(500);
  await shot(
    "channel-created",
    page,
    [
      page.getByRole("tab", { name: "Rules" }),
      page.getByRole("button", { name: "New channel" }),
      test,
    ],
    { mark: test, pad: 20 },
  );

  await page.goto("/settings/notifications");
  await page.getByRole("button", { name: "Actions for this rule" }).click();
  await page.getByRole("menuitem", { name: "Edit" }).click();
  await at(page, 900);
  await dialog.getByLabel("Slack #ops (Slack)").check();
  const save = dialog.getByRole("button", { name: "Save changes" });
  await shot(
    "rule-to-slack",
    page,
    [dialog.getByText("Edit rule"), dialog.locator("form"), save],
    { mark: [dialog.getByText("Slack #ops (Slack)"), save], pad: 18 },
  );
  await save.click();
  await save.waitFor({ state: "detached" });
}

/** The signing secret a new webhook channel comes with. */
async function webhook({ shot }: Docs, page: Page) {
  await at(page, 900);
  await page.goto("/settings/notifications?tab=channels");
  await page.getByRole("button", { name: "New channel" }).click();
  const dialog = page.locator("dialog[open]");
  await dialog.getByLabel("Name").fill("Incident bot");
  const url = dialog.getByLabel("Endpoint URL");
  await url.fill("https://bot.example.com/runwisp");
  const copy = dialog.getByRole("button", { name: "Copy" });
  await shot(
    "webhook-channel",
    page,
    [
      dialog.getByText("New channel"),
      dialog.locator("form"),
      dialog.getByRole("button", { name: "Create channel" }),
    ],
    { mark: [url, copy], pad: 24 },
  );
}

/** Several rules as sentences, and a task switched off. */
async function moreRules({ shot, org, apiPost, apiGet }: Docs, page: Page) {
  const { notifier } = await apiPost(`${org}/notifiers`, {
    type: "pagerduty",
    displayName: "On-call",
    enabled: true,
    config: {},
    secrets: { routing_key: "0".repeat(32) },
  });
  const { notifiers } = await apiGet(`${org}/notifiers`);
  const slack = notifiers.find((n: { type: string }) => n.type === "slack");
  await apiPost(`${org}/notification-routes`, {
    enabled: true,
    kinds: ["run.failed", "run.timeout", "run.crashed", "run.recovered"],
    taskGlob: "nightly-backup",
    notifierIds: [notifier.id],
  });
  await apiPost(`${org}/notification-routes`, {
    enabled: true,
    kinds: ["run.succeeded"],
    taskGlob: "deploy-*",
    notifierIds: [slack.id],
  });
  await at(page, 420);
  await page.goto("/settings/notifications");
  await page.getByText("deploy-*").waitFor();
  await page.waitForTimeout(300);
  await shot("rules", page, [
    page.getByRole("tab", { name: "Rules" }),
    page.getByRole("button", { name: "New rule" }),
    page.getByRole("button", { name: "Actions for this rule" }).last(),
  ]);

  await page.goto("/tasks");
  await page.getByRole("link", { name: /send-invoices/ }).click();
  await page.getByRole("tab", { name: "Notifications" }).click();
  const off = page.getByRole("switch").first();
  await off.waitFor();
  await at(page, 640);
  await page.waitForTimeout(700);
  await shot(
    "task-notifications",
    page,
    [
      page.getByRole("tab", { name: "Runs" }),
      off,
      page.getByRole("button", { name: /New rule for this task/ }),
    ],
    { mark: [page.getByRole("tab", { name: "Notifications" }), off], pad: 20 },
  );
}

/** One crontab line on db-01, from pasting it to the morning it's missed. */
async function checkIns(docs: Docs, page: Page) {
  const { shot, org, orgId, apiGet, base, databaseUrl } = docs;
  const name = "rotate-exports";
  await at(page, 640);
  await page.goto("/check-ins/new");
  const paste = page.getByLabel("Paste from crontab -l");
  await paste.fill("0 2 * * * /usr/local/bin/rotate-exports.sh");
  const copy = page.getByRole("button", { name: "Copy" }).first();
  await copy.waitFor();
  await page.waitForTimeout(500);
  const card = [
    page.getByRole("tab", { name: "Crontab" }),
    page.locator("main pre").last(),
  ];
  await shot("check-in-crontab", page, card, { mark: [paste, copy] });
  await copy.click();
  await page.getByText("Waiting for a ping").waitFor();
  const { key } = await apiGet(`${org}/ping-key`);
  await fetch(`${base}/ping/${key}/${name}?machine=db-01`);
  const connected = page.getByText("Connected", { exact: true });
  await connected.waitFor();
  await at(page, 760);
  await page.waitForTimeout(500);
  await shot(
    "check-in-connected",
    page,
    [
      page.getByLabel("Name"),
      page.getByRole("link", { name: "Open" }),
      card[1],
    ],
    { mark: connected },
  );

  // A week of pings at 02:04, and none last night.
  const due = new Date();
  due.setHours(2, 0, 0, 0);
  if (due.getTime() > Date.now() - 3_600_000) due.setDate(due.getDate() - 1);
  const night = (n: number) => due.getTime() - n * 86_400_000;
  const sql = openStationDb(databaseUrl);
  try {
    await sql`DELETE FROM org.checkin_pings WHERE org_id = ${orgId} AND checkin = ${name}`;
    for (let n = 1; n < 12; n++)
      await sql`INSERT INTO org.checkin_pings (org_id, checkin, host, at, exit_code) VALUES (${orgId}, ${name}, 'db-01', ${night(n) + 240_000 + n * 7000}, 0)`;
    await sql`INSERT INTO org.checkin_pings (org_id, checkin, host, at) VALUES (${orgId}, ${name}, 'db-01', ${night(0)})`;
    await sql`UPDATE org.checkin_hosts SET joined = true, alerted = true, first_ping_at = ${night(12)}, last_ping_at = ${night(1) + 247_000}, missed_at = ${night(0)}, last_missed_at = ${night(0)} WHERE org_id = ${orgId} AND checkin = ${name}`;
  } finally {
    await sql.close();
  }
  await page.goto(`/check-ins/${name}`);
  await page.getByText("Missed").first().waitFor();
  await at(page, 700);
  await page.waitForTimeout(700);
  await shot("check-in-missed", page, [
    page.getByRole("tablist").last(),
    page.getByText("Success").nth(2),
  ]);
  await page.getByRole("tab", { name: "Settings" }).click();
  await page.waitForTimeout(500);
  await at(page, 600);
  await shot("check-in-settings", page, [
    page.getByRole("tablist").last(),
    page.getByText("Notification rules"),
  ]);
}

/** Inviting a colleague, seen from both sides. */
async function invite({ openPage, shot }: Docs, page: Page) {
  await at(page, 800);
  await page.goto("/members/invite");
  await page.getByLabel(/Full name/).fill("Sam Lee");
  await page.getByLabel("Email").fill("sam@example.com");
  await page.getByText("Operator", { exact: true }).click();
  await page.getByText("Developer", { exact: true }).click();
  await page.mouse.move(0, 0);
  const role = page.locator("button", { hasText: "Operator" }).last();
  const send = page.getByRole("button", { name: "Send invitation" });
  await shot("invite-member", page, [page.getByText("Full name"), role, send], {
    mark: [page.getByLabel("Email"), role, send],
    pad: 24,
  });
  await send.click();
  const link = page.getByText(/Send this link/);
  await link.waitFor();
  await at(page, 420);
  await page.waitForTimeout(300);
  await shot("invite-link", page, [
    link,
    page.locator("main input").first(),
    page.locator("main button").first(),
    page.getByText("Back to members"),
  ]);
  const url = await page.evaluate(
    () =>
      [...document.querySelectorAll("input, code, pre")]
        .map((e) => (e as HTMLInputElement).value ?? e.textContent)
        .find((t) => t?.includes("/invite/")) ?? "",
  );
  const sam = await openPage({ signedIn: false, height: 640 });
  await sam.goto(url.trim());
  await sam.getByText("Join Acme").first().waitFor();
  await sam.waitForTimeout(500);
  await shot(
    "invite-accept",
    sam,
    [
      sam.locator("svg").first(),
      sam.getByRole("button", { name: "Create account to accept" }),
    ],
    {
      mark: sam.getByRole("button", { name: "Create account to accept" }),
      pad: 32,
    },
  );
}

/** Turning on two-factor sign-in, up to the QR code. */
async function twoFactor({ shot }: Docs, page: Page) {
  await at(page, 900);
  await page.goto("/profile");
  await page.getByLabel("Two-factor sign-in").click();
  const dialog = page.locator("dialog[open]");
  await dialog.getByLabel("Password").fill(USER.password);
  await dialog.getByRole("button", { name: "Continue" }).click();
  const code = dialog.getByLabel("Code from your authenticator app");
  await code.waitFor();
  await page.waitForTimeout(500);
  await shot(
    "two-factor",
    page,
    [
      dialog.getByText("Scan the QR code"),
      dialog.locator("form"),
      dialog.getByRole("button", { name: "Turn on" }),
    ],
    { pad: 24 },
  );
}

async function license({ shot }: Docs, page: Page) {
  await at(page, 800);
  await page.goto("/station");
  const get = page.getByText("Get a free Early Access key");
  await get.waitFor();
  await shot(
    "license",
    page,
    [
      page.getByText("License", { exact: true }).last(),
      get,
      page.getByRole("button", { name: "Save key" }),
    ],
    { mark: get, pad: 24 },
  );
}
