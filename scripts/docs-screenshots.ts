#!/usr/bin/env bun
// docs-screenshots.ts: regenerate the screenshots of the user docs,
// docs/images/*.webp, from throwaway stations (lib/demo-station.ts).
//
//   moon run docs-screenshots               all of them
//   moon run docs-screenshots -- tasks      one group (docs-screenshots/tasks.ts)
//   ... -- tasks --only run-log,new-task    write only these, to iterate
//   ... -- tasks --keep                     leave the station up until Ctrl-C
//
// Every group gets a fresh station with the same small company in it, so a
// group may change anything without spoiling another's pictures.

import { join } from "node:path";
import type { Locator, Page } from "playwright";
import { fail, log, ok, sleep } from "./lib/dev-api-client.mjs";
import {
  REPO_ROOT,
  startDemoStation,
  takeShot,
  USER,
  type DemoStation,
  type DemoTask,
  type ShotOptions,
} from "./lib/demo-station.ts";

export type Docs = DemoStation & {
  /** Writes docs/images/<name>.webp. */
  shot: (
    name: string,
    page: Page,
    target: Page | Locator | Locator[],
    options?: ShotOptions,
  ) => Promise<void>;
};

const GROUPS = ["start", "tasks", "team"];

// The company in the pictures: two web servers and a database server.
const TASKS: DemoTask[] = [
  {
    name: "nightly-backup",
    runners: ["db-01"],
    cron: "0 3 * * *",
    every: 1440,
    secs: [240, 420],
    script: `echo "Dumping database shop"
sleep 2
echo "Wrote /var/backups/shop.sql.gz (1.8 GB)"
sleep 1
echo "Copied to s3://acme-backups"
echo "Deleted 1 backup older than 30 days"`,
  },
  {
    name: "vacuum-database",
    runners: ["db-01"],
    cron: "45 */3 * * *",
    every: 180,
    secs: [60, 200],
    script: "echo vacuumed",
  },
  {
    name: "clear-cache",
    runners: ["web-01", "web-02"],
    cron: "0 * * * *",
    every: 60,
    secs: [2, 9],
    script: 'echo "Cleared 3214 files"',
  },
  {
    name: "send-invoices",
    runners: ["web-01"],
    cron: "0 8 * * MON-FRI",
    every: 1440,
    secs: [30, 90],
    failed: [5],
    script: `echo "Sending 42 invoices"
sleep 1
echo "Connecting to smtp.example.com:587"
echo "error: connection refused" >&2
exit 1`,
  },
  {
    name: "deploy-shop",
    runners: ["web-02"],
    every: 700,
    secs: [50, 120],
    script: 'echo "Deploying $VERSION"\nsleep 5\necho "Done"',
    extra: {
      inputDefinition: {
        VERSION: {
          type: "string",
          kind: "env",
          default: "main",
          description: "Git tag or branch to deploy",
          order: 0,
        },
      },
    },
  },
];

const args = process.argv.slice(2);
const only = args.includes("--only")
  ? args.splice(args.indexOf("--only"), 2)[1].split(",")
  : undefined;
const keep = args.includes("--keep") && args.splice(args.indexOf("--keep"), 1);
for (const a of args)
  if (!GROUPS.includes(a)) fail(`no group "${a}" (${GROUPS.join(", ")})`);

for (const group of args.length ? args : GROUPS) {
  const demo = await startDemoStation({
    name: `docs-${group}`,
    port: Number(process.env.PORT ?? 8710) + 10 * GROUPS.indexOf(group),
    org: "Acme",
    runners: ["web-01", "web-02", "db-01"],
    tasks: TASKS,
    days: 7,
  });
  // Two runs with a real log: one that went well, one that didn't (which also
  // puts a notification under the bell).
  await demo.runTask("nightly-backup");
  await demo.runTask("send-invoices");
  await sleep(5000);

  const { shoot } = await import(`./docs-screenshots/${group}.ts`);
  const docs: Docs = {
    ...demo,
    shot: async (name, page, target, options) => {
      if (only && !only.includes(name)) return;
      const out = join(REPO_ROOT, "docs", "images", `${name}.webp`);
      await takeShot(page, target, out, options);
    },
  };
  try {
    await shoot(docs);
  } catch (e) {
    console.error(e);
    if (!keep) process.exit(1);
  }
  if (keep) {
    log(
      `station up at ${demo.base} (${USER.email} / ${USER.password}), Ctrl-C to stop`,
    );
    await new Promise(() => {});
  }
}
ok("done");
process.exit(0);
