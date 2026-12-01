// protocol-e2e-lifecycle.ts: the scenarios of scripts/protocol-e2e.ts that
// load, multiply and restart its processes: ack backpressure, two installs on
// one runner, a daemon restart and a station restart.

import { type ChildProcess } from "node:child_process";
import { cpSync } from "node:fs";
import { join } from "node:path";
import { log, ok, warn, sleep } from "./dev-api-client.mjs";
import {
  apiCall,
  apiGet,
  apiPost,
  expect,
  newInstall,
  startDaemon,
  startStation,
  station,
  stopChild,
  stopping,
  until,
  type Install,
  type Run,
  type Runner,
  type Task,
} from "./protocol-e2e-harness.ts";

type Lifecycle = {
  r: Runner;
  bin: string;
  token: string;
  toml: string;
  // The install the core scenarios ran on, and its daemon.
  installA: Install;
  daemonA: ChildProcess;
  // Runs e2e-flood makes: every instance exits 7 until it gives up.
  floodRuns: number;
};

export async function lifecycle(c: Lifecycle) {
  const { r } = c;

  // 9. Ack backpressure: a service flapping all its instances at once sends
  // execution updates far past the daemon's unacked window
  // (welcome.maxUnackedUpdates), faster than the station applies them. Every
  // run still lands, with its exit code and its stored log, and the
  // connection holds.
  log(`ack backpressure (${c.floodRuns} service runs)`);
  {
    const runsPath = `/api/v1/orgs/${r.org}/runs?taskId=${r.task("e2e-flood").id}`;
    const count = async (filter = "") =>
      (await apiGet(`${runsPath}&limit=1${filter}`)).total;
    // Runs whose log the station stores. A run's upload:request must not
    // overtake its queued updates: the station refuses a run it hasn't
    // recorded for good, and the log never arrives.
    const storedLogs = async () => {
      let n = 0;
      let after = "";
      do {
        const page = await apiGet(
          `${runsPath}&limit=200${after && `&after=${encodeURIComponent(after)}`}`,
        );
        n += page.runs.filter((x: Run) => x.hasStoredLog).length;
        after = page.nextCursor ?? "";
      } while (after);
      return n;
    };
    // Only a stream-mode service uploads its runs' logs.
    await r.streamLogs("e2e-flood");
    const before = await r.connectionsEver();
    const started = Date.now();
    await r.serviceControl("e2e-flood", "start");
    await until(
      `${c.floodRuns} e2e-flood runs to end err with exit 7`,
      async () => (await count("&status=err&exitCode=7")) === c.floodRuns,
    );
    expect(
      (await count()) === c.floodRuns,
      `exactly ${c.floodRuns} e2e-flood runs`,
      await count(),
    );
    expect(
      (await r.connectionsEver()) === before,
      "the daemon stayed on one connection through the flood",
      (await r.connectionsEver()) - before,
    );
    ok(`${c.floodRuns} runs landed err/7 in ${Date.now() - started} ms`);
    let stored = 0;
    const deadline = Date.now() + 60_000;
    while ((stored = await storedLogs()) < c.floodRuns && Date.now() < deadline)
      await sleep(1000);
    expect(
      stored === c.floodRuns,
      `every e2e-flood run has its log stored`,
      stored,
    );
    ok(`${stored} logs stored`);
    // Or the station starts it again on every install that connects.
    await r.serviceControl("e2e-flood", "stop");
  }

  // 10. Two installs on one runner token (each its own data dir, so its own
  // install id), sharing the runner's one catalog as the spec expects. Runs
  // go to either; a stop reaches the install running it.
  log("two installs on one runner");
  {
    const names = (ts: Task[]) => ts.map((t) => t.name).sort();
    const catalog = names([...r.tasks.values()]);
    const [{ fingerprint: fpA }] = await r.openConns();
    const installB = await newInstall("B", c.toml);
    let daemonB = startDaemon(installB, c.bin, c.token);
    const conns = await until("installs A and B connected", async () => {
      const cs = await r.openConns();
      return cs.length === 2 && new Set(cs.map((x) => x.fingerprint)).size === 2
        ? cs
        : null;
    });
    expect(
      JSON.stringify(names(await r.runnerTasks())) === JSON.stringify(catalog),
      "the runner keeps its catalog with both installs connected",
      names(await r.runnerTasks()),
    );
    ok("both connected, catalog unchanged");

    const seen = new Set<string>();
    for (let i = 0; i < 12 && seen.size < 2; i++) {
      const id = await r.dispatch("e2e-sleep");
      const first = await until("the run's first line", async () => {
        const t = await apiCall(
          "GET",
          `${r.runnerPath}/runs/${id}/logs?fromLine=0&limit=1`,
          undefined,
          { allowFail: true },
        );
        const text: string | undefined = t.json?.lines?.[0]?.text;
        return t.status === 200 && text?.startsWith("started on ") && text;
      });
      const on = first.slice("started on ".length);
      await apiPost(`${r.runnerPath}/runs/${id}/stop`, {});
      const run = await r.finished("e2e-sleep", id);
      expect(
        run.status === "stopped",
        `a run on install ${on} ends stopped`,
        run,
      );
      seen.add(on);
    }
    expect(seen.size === 2, "runs went to both installs", [...seen]);
    ok("runs on A and on B were each stopped through their install");

    // A copy of B's data dir (B's install id) connecting: the station keeps
    // the newest connection and tells the older one, B, not to come back.
    await stopChild(daemonB);
    const installC = await newInstall("C");
    cpSync(installB.dir, installC.dir, {
      recursive: true,
      filter: (src) => !/(daemon\.pid|runwisp\.sock)$/.test(src),
    });
    daemonB = startDaemon(installB, c.bin, c.token);
    const fpB = conns.find((x) => x.fingerprint !== fpA)!.fingerprint;
    const connB = await until("install B back", async () => {
      const cs = (await r.openConns()).filter((x) => x.fingerprint === fpB);
      return cs.length === 1 && cs[0].id;
    });
    stopping.add(daemonB); // told not to reconnect, it may stop
    const daemonC = startDaemon(installC, c.bin, c.token);
    await until("the copy to replace B", async () => {
      const cs = await r.openConns();
      const dup = cs.filter((x) => x.fingerprint === fpB);
      return cs.length === 2 && dup.length === 1 && dup[0].id !== connB;
    });
    const settled = await r.connectionsEver();
    await sleep(15_000);
    expect(
      (await r.connectionsEver()) === settled &&
        (await r.openConns()).length === 2,
      "no reconnect fight over the shared install id for 15 s",
      (await r.connectionsEver()) - settled,
    );
    ok("the copy holds the install id, B stays off");
    await stopChild(daemonC);
    await stopChild(daemonB);
  }

  // 11. Daemon restart: a run cut short by the shutdown still ends, the
  // runner reconnects, and dispatch works again.
  log("daemon restart");
  {
    const id = await r.dispatch("e2e-sleep");
    await r.waitStatus(
      "e2e-sleep",
      id,
      (x) => x.status === "running",
      "to start",
    );
    await stopChild(c.daemonA);
    startDaemon(c.installA, c.bin, c.token);
    const run = await r.finished("e2e-sleep", id);
    expect(
      run.status === "stopped",
      "a run cut short by the daemon's shutdown ends stopped",
      run,
    );
    const again = await r.finished("e2e-fail", await r.dispatch("e2e-fail"));
    expect(again.exitCode === 3, "dispatch works after the restart", again);
    ok("ended stopped, reconnected, dispatched again");
  }

  // 12. Station restart: a run going on meanwhile still reports its end, and
  // dispatch works again once the daemon is back.
  log("station restart");
  if (!station) {
    warn("skipped: set E2E_STATION_CMD to let the script restart it");
    return;
  }
  const id = await r.dispatch("e2e-slow");
  await r.waitStatus("e2e-slow", id, (x) => x.status === "running", "to start");
  await stopChild(station);
  await startStation();
  const run = await r.finished("e2e-slow", id);
  expect(
    run.status === "err" && run.exitCode === 4,
    "a run that ended across the restart lands err, exit 4",
    run,
  );
  const again = await r.finished("e2e-fail", await r.dispatch("e2e-fail"));
  expect(again.exitCode === 3, "dispatch works after the restart", again);
  ok("run ended across the restart, dispatched again");
}
