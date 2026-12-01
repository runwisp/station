// daemon-build.ts: build the runwisp daemon from origin/station into a
// dedicated worktree at tmp/connect-daemon/runwisp, cached across runs. Used by
// connect-daemon.ts and readme-screenshot.ts (no released daemon speaks
// runwisp.v1 yet).

import { spawnSync } from "node:child_process";
import { existsSync, mkdirSync } from "node:fs";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";
import { log, ok, fail } from "./dev-api-client.mjs";

const REPO_ROOT = join(dirname(fileURLToPath(import.meta.url)), "..", "..");
const CACHE_DIR = join(REPO_ROOT, "tmp", "connect-daemon");
const WORKTREE = join(CACHE_DIR, "runwisp");
const BINARY = join(WORKTREE, "apps", "runwisp", "runwisp");

function git(args: string[], cwd?: string) {
  const res = spawnSync("git", args, { cwd, stdio: "inherit" });
  if (res.status !== 0) fail(`git ${args.join(" ")} failed`);
}
// RUNWISP_DIR, or the managed clone, resolved by the shared shell helper.
function daemonSrc(): string {
  const res = spawnSync(
    "sh",
    [
      "-c",
      '. scripts/lib/daemon-src.sh && runwisp_daemon_src "$PWD" && printf %s "$RUNWISP_DIR"',
    ],
    {
      cwd: REPO_ROOT,
      stdio: ["ignore", "pipe", "inherit"],
      encoding: "utf8",
    },
  );
  if (res.status !== 0 || !res.stdout)
    fail(
      "could not resolve the runwisp daemon repo (set RUNWISP_DIR to a checkout)",
    );
  return res.stdout;
}
/** Returns the daemon binary path, building it unless cached. */
export function buildDaemon(rebuild = false): string {
  if (existsSync(BINARY) && !rebuild) {
    ok(`using cached daemon binary (${BINARY}); pass --rebuild to refresh`);
    return BINARY;
  }
  const src = daemonSrc();
  mkdirSync(CACHE_DIR, { recursive: true });
  log(
    "fetching origin/station and building the daemon (headless, no UI build)",
  );
  git(["-C", src, "fetch", "origin", "station"]);
  if (existsSync(join(WORKTREE, ".git")))
    git(["-C", WORKTREE, "checkout", "--force", "--detach", "origin/station"]);
  else
    git([
      "-C",
      src,
      "worktree",
      "add",
      "--force",
      "--detach",
      WORKTREE,
      "origin/station",
    ]);
  const build = spawnSync("bash", ["scripts/build.sh"], {
    cwd: join(WORKTREE, "apps", "runwisp"),
    stdio: "inherit",
  });
  if (build.status !== 0) fail("daemon build failed");
  ok(`built daemon (${BINARY})`);
  return BINARY;
}
