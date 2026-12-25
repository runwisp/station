#!/usr/bin/env bun
// readme-screenshot.ts: regenerate the README hero, docs/assets/station-overview.webp,
// from a throwaway station filled with made-up data (lib/demo-station.ts).
//
//   moon run readme-screenshot
//
// Four real daemons, two days of invented successful runs, and one long task
// started for real so something is running. Needs cwebp, plus podman or docker.
// The moon task builds the dashboard first.

import { join } from "node:path";
import { ok, sleep } from "./lib/dev-api-client.mjs";
import {
  REPO_ROOT,
  startDemoStation,
  takeShot,
  type DemoTask,
} from "./lib/demo-station.ts";

// `every` paces the invented runs. The overview reads the newest 100 runs, so
// keep the total rate near a few an hour or the hourly chart only covers the
// last few hours.
const TASKS: DemoTask[] = [
  {
    name: "rotate-logs",
    runners: ["web-eu-1"],
    cron: "0 * * * *",
    every: 60,
    script: "echo rotated",
    secs: [2, 9],
  },
  {
    name: "warm-cache",
    runners: ["web-eu-1"],
    cron: "30 * * * *",
    every: 60,
    script: "echo warmed",
    secs: [20, 75],
  },
  {
    name: "sitemap-build",
    runners: ["web-eu-2"],
    cron: "15 */2 * * *",
    every: 120,
    script: "echo built",
    secs: [40, 140],
  },
  {
    name: "renew-certs",
    runners: ["web-eu-2"],
    cron: "0 5 * * *",
    every: 1440,
    script: "echo renewed",
    secs: [5, 15],
  },
  {
    name: "pg-backup",
    runners: ["db-primary"],
    cron: "0 2 * * *",
    every: 1440,
    script: "echo backed up",
    secs: [300, 520],
  },
  {
    name: "vacuum-analyze",
    runners: ["db-primary"],
    cron: "45 */3 * * *",
    every: 180,
    script: "echo vacuumed",
    secs: [60, 200],
  },
  {
    name: "export-reports",
    runners: ["db-primary"],
    cron: "0 7 * * *",
    every: 1440,
    script: "echo exported",
    secs: [30, 90],
  },
  {
    name: "nightly-e2e",
    runners: ["build-01"],
    cron: "0 1 * * *",
    every: 1440,
    script: "echo passed",
    secs: [600, 900],
  },
  {
    name: "prune-images",
    runners: ["build-01"],
    cron: "20 */4 * * *",
    every: 240,
    script: "echo pruned",
    secs: [10, 40],
  },
  {
    name: "deploy-api",
    runners: ["build-01"],
    every: 480,
    script: "echo deploying; sleep 600; echo deployed",
    secs: [90, 180],
  },
];

const demo = await startDemoStation({
  name: "readme-screenshot",
  port: Number(process.env.PORT ?? 8797),
  org: "Acme Labs",
  runners: ["web-eu-1", "web-eu-2", "db-primary", "build-01"],
  tasks: TASKS,
  days: 2,
});
await demo.runTask("deploy-api");
await sleep(3000); // let the dispatch reach the daemon and report running
const page = await demo.openPage({ width: 1440, height: 900 });
await page.getByText("4/4 online").waitFor();
await takeShot(
  page,
  page,
  join(REPO_ROOT, "docs", "assets", "station-overview.webp"),
);
ok("done");
process.exit(0);
