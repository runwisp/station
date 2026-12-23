#!/usr/bin/env bun
// protocol-e2e.ts: run a REAL runwisp daemon against a running station and
// walk the runwisp.v1 protocol end to end through the REST API: task sync,
// dispatch, exit codes and signals, archived and streamed logs, live log
// replay, stop, service control, log rotation, ack backpressure, two installs
// on one runner, a daemon restart and (opt-in) a station restart. Exits
// non-zero on the first broken expectation.
//
//   moon run dev                 (or any station on RUNWISP_API_BASE)
//   bun scripts/protocol-e2e.ts
//
// Env:
//   RUNWISP_API_BASE        station base URL (default http://127.0.0.1:8787)
//   E2E_EMAIL, E2E_PASSWORD account to log in as (default the dev account;
//                           signed up with RUNWISP_SETUP_TOKEN if missing)
//   RUNWISP_DAEMON_BIN      daemon binary to use; otherwise built from
//                           origin/main (scripts/lib/daemon-build.ts)
//   E2E_STATION_CMD         shell command that runs a station serving
//                           RUNWISP_API_BASE: the script then starts it, and
//                           restarts it for the station-restart scenario
//                           (skipped without it). Its output goes to
//                           tmp/protocol-e2e/station.log.

import { log, ok } from "./lib/dev-api-client.mjs";
import { buildDaemon } from "./lib/daemon-build.ts";
import {
  apiCall,
  apiGet,
  expect,
  newInstall,
  runnerApi,
  setup,
  startDaemon,
  terminal,
  until,
  type Run,
  type Task,
} from "./lib/protocol-e2e-harness.ts";
import { lifecycle } from "./lib/protocol-e2e-lifecycle.ts";

const LINES = 3000;
// e2e-rotate prints ROTATE_LINES fixed-width lines under a ROTATE_CAP byte
// log cap with drop_old, so the log rotates a few times.
const ROTATE_LINES = 2000;
const ROTATE_CAP = 4096;
// e2e-flood: FLOOD_INSTANCES instances that each exit at once and restart
// FLOOD_RESTARTS times: that many runs in a second or two.
const FLOOD_INSTANCES = 50;
const FLOOD_RESTARTS = 9;
const FLOOD_RUNS = FLOOD_INSTANCES * (FLOOD_RESTARTS + 1);
const TOML_BODY = `
[tasks.e2e-lines]
run = 'i=1; while [ $i -le ${LINES} ]; do echo "line $i"; i=$((i+1)); done'

[tasks.e2e-rotate]
log_max_size = '${ROTATE_CAP}B'
log_on_full = 'drop_old'
run = 'i=1; while [ $i -le ${ROTATE_LINES} ]; do printf "line %06d\\n" $i; i=$((i+1)); done'

[tasks.e2e-slow]
run = 'sleep 6; exit 4'

[tasks.e2e-fail]
run = 'echo boom >&2; exit 3'

[tasks.e2e-kill]
run = 'kill -9 $$'

[tasks.e2e-sleep]
run = 'echo "started on $E2E_INSTALL"; sleep 300'

[tasks.e2e-locked]
manual_trigger = false
cron = '*/5 * * * * *'
run = 'echo scheduled'

[services.e2e-svc]
run = 'while true; do echo alive; sleep 1; done'

[services.e2e-flood]
autostart = false
instances = ${FLOOD_INSTANCES}
restart_delay = '0s'
restart_attempts = ${FLOOD_RESTARTS}
run = 'exit 7'
`;

// --- main ---------------------------------------------------------------------
const { org, runnerId, token } = await setup();
const runner = runnerApi(org, runnerId);
const bin = process.env.RUNWISP_DAEMON_BIN ?? buildDaemon();
const installA = await newInstall("A", TOML_BODY);
const daemonA = startDaemon(installA, bin, token);

// 1. tasks:sync: every runwisp.toml task shows up, with what it declares.
log("tasks:sync");
const TASK_COUNT = TOML_BODY.match(/^\[(tasks|services)\./gm)!.length;
const synced = await until("the runner's tasks to sync", async () => {
  const mine = await runner.runnerTasks();
  return mine.length === TASK_COUNT && mine;
});
for (const t of synced) runner.tasks.set(t.name, t);
expect(
  runner.task("e2e-svc").kind === "service",
  "e2e-svc syncs as a service",
  runner.task("e2e-svc").kind,
);
const detail = async (name: string): Promise<Task> =>
  (await apiGet(`/api/v1/orgs/${org}/tasks/${runner.task(name).id}`)).task.task;
expect(
  (await detail("e2e-locked")).manualTrigger === false,
  "e2e-locked syncs manualTrigger=false",
  (await detail("e2e-locked")).manualTrigger,
);
expect(
  (await detail("e2e-lines")).manualTrigger !== false,
  "e2e-lines may be started by hand",
);
ok(`${TASK_COUNT} tasks synced`);

// 2. manual_trigger = false: the station refuses a manual run itself.
log("manualTrigger");
{
  const { status } = await apiCall(
    "POST",
    `${runner.runnerPath}/tasks/${runner.task("e2e-locked").id}/dispatch`,
    {},
    { allowFail: true },
  );
  expect(
    status >= 400 && status < 500,
    "dispatching a manual_trigger=false task is refused",
    status,
  );
  ok(`refused with HTTP ${status}`);
  // ...but its schedule still runs: the station dispatches it, the daemon
  // must not refuse that.
  const r = await until("a scheduled e2e-locked run to finish", async () => {
    const { runs } = await apiGet(
      `/api/v1/orgs/${org}/tasks/${runner.task("e2e-locked").id}/runs`,
    );
    return (runs as Run[]).find((x) => terminal.has(x.status));
  });
  expect(r.status === "ok", "a scheduled e2e-locked run ends ok", r);
  ok("its schedule still runs");
}

// 3. A run that streams its log: exit 0, every line stored, in order.
log("dispatch + streamed log");
{
  await runner.streamLogs("e2e-lines");
  const id = await runner.dispatch("e2e-lines");
  const r = await runner.finished("e2e-lines", id);
  expect(
    r.status === "ok" && r.exitCode === 0,
    "e2e-lines ends ok with exit 0",
    r,
  );
  const { lines, firstLine } = await runner.storedLog(id);
  const got = lines
    .filter((l) => /line \d+$/.test(l))
    .map((l) => Number(l.split(" ").pop()));
  expect(
    got.length === LINES && got.every((n, i) => n === i + 1),
    `stored log holds lines 1..${LINES} in order`,
    got.length,
  );
  expect(firstLine === 0, "an unrotated log starts at line 0", firstLine);
  // The run ended, so the range endpoint serves the station's stored copy
  // (the daemon drops its own once the archive is uploaded).
  const tail = await apiGet(
    `${runner.runnerPath}/runs/${id}/logs?fromLine=-5&limit=5`,
  );
  const tailText = tail.lines.map((l: { text: string }) => l.text);
  expect(
    tail.final === true &&
      tailText.join("\n") ===
        Array.from({ length: 5 }, (_, i) => `line ${LINES - 4 + i}`).join("\n"),
    "a finished run's tail is its last stored lines, and final",
    tail,
  );
  ok(`${LINES} lines stored`);
}

// 4. drop_old rotation: the stored log is the two newest segments (the
// rotated-away `.prev` one and the current one), a contiguous run of lines up
// to the last one printed, and firstLine numbers its first line.
log("log rotation (drop_old)");
{
  await runner.streamLogs("e2e-rotate");
  const id = await runner.dispatch("e2e-rotate");
  const r = await runner.finished("e2e-rotate", id);
  expect(r.status === "ok", "e2e-rotate ends ok", r);
  const { lines, firstLine } = await runner.storedLog(id);
  const rotated = /\[SYSTEM\] Log rotated: /;
  expect(
    rotated.test(lines[0] ?? ""),
    "the stored log opens with the rotation notice",
    lines.slice(0, 2),
  );
  const got = lines
    .filter((l) => /^line \d{6}$/.test(l))
    .map((l) => Number(l.slice(5)));
  expect(
    got.length > 0 &&
      got.at(-1) === ROTATE_LINES &&
      got.every((n, i) => n === got[0] + i),
    `stored lines are contiguous and end at ${ROTATE_LINES}`,
    [got[0], got.at(-1), got.length],
  );
  // Replay the writer: a printed line that would push the segment past the
  // cap first starts a new one, opened by the rotation notice. Every line
  // written, the notices included, takes the next absolute number. The
  // stored log starts where the segment before the last one does.
  const lineBytes = "line 000001\n".length;
  const noticeBytes = lines[0].length + 1;
  let abs = 0,
    size = 0,
    lastNotice = -1,
    firstPrinted = 1,
    prevNotice = -1,
    prevFirst = 1;
  for (let n = 1; n <= ROTATE_LINES; n++) {
    if (size + lineBytes > ROTATE_CAP) {
      prevNotice = lastNotice;
      prevFirst = firstPrinted;
      lastNotice = abs++;
      size = noticeBytes;
      firstPrinted = n;
    }
    abs++;
    size += lineBytes;
  }
  expect(
    got[0] === prevFirst,
    `the stored log starts with line ${prevFirst}`,
    got[0],
  );
  expect(
    firstLine === prevNotice,
    `firstLine is the stored log's absolute first line (${prevNotice})`,
    firstLine,
  );
  ok(`rotated: lines ${got[0]}..${ROTATE_LINES} from line ${firstLine}`);
}

// 5. Exit code and failure verdict.
log("failing run");
{
  const id = await runner.dispatch("e2e-fail");
  const r = await runner.finished("e2e-fail", id);
  expect(
    r.status === "err" && r.exitCode === 3 && r.isFailure === true,
    "e2e-fail ends err, exit 3, isFailure",
    r,
  );
  ok("err, exit 3");
}

// 6. A signal kill is reported by name.
log("signal");
{
  const id = await runner.dispatch("e2e-kill");
  const r = await runner.finished("e2e-kill", id);
  expect(
    r.status === "err" && r.signal === "SIGKILL" && r.exitCode == null,
    "e2e-kill ends err, killed by SIGKILL, no exit code",
    r,
  );
  ok("killed by SIGKILL");
}

// 7. Stop a running run.
log("stop");
{
  const id = await runner.dispatch("e2e-sleep");
  await runner.waitStatus(
    "e2e-sleep",
    id,
    (r) => r.status === "running",
    "to start",
  );
  // log:subscribe straight from the runner while the run goes on.
  const tail = await until("the live tail to show the first line", async () => {
    const t = await apiGet(
      `${runner.runnerPath}/runs/${id}/logs?fromLine=-5&limit=5`,
    );
    return t.lines.at(-1)?.text?.startsWith("started on ") ? t : null;
  });
  expect(tail.final === false, "a running run's tail is not final", tail);
  ok("live tail read from the runner");
  const { status } = await apiCall(
    "POST",
    `${runner.runnerPath}/runs/${id}/stop`,
    {},
    { allowFail: true },
  );
  expect(status === 202, "stop accepted", status);
  const r = await runner.finished("e2e-sleep", id);
  expect(r.status === "stopped", "e2e-sleep ends stopped", r);
  ok("stopped");
}

// 8. Service status and control.
log("service");
{
  const svc = runner.task("e2e-svc").id;
  const svcState = (want: string, n: number) =>
    until(`e2e-svc ${want} with ${n} running`, async () => {
      const { status, json } = await apiCall(
        "GET",
        `/api/v1/orgs/${org}/tasks/${svc}/service/status`,
        undefined,
        { allowFail: true },
      );
      return status === 200 &&
        json.status?.state === want &&
        json.status.runningInstances === n
        ? json.status
        : null;
    });
  await svcState("running", 1);
  await runner.serviceControl("e2e-svc", "stop");
  await svcState("stopped", 0);
  await runner.serviceControl("e2e-svc", "start");
  await svcState("running", 1);
  ok("running, stopped, running again");
}

await lifecycle({
  r: runner,
  bin,
  token,
  toml: TOML_BODY,
  installA,
  daemonA,
  floodRuns: FLOOD_RUNS,
});

ok("protocol e2e passed");
process.exit(0);
