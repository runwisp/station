import { test } from "bun:test";
import { STATION_RUN_STATUSES } from "@runwisp/station-common";
import { runStory, runNeverStarted, runTitleMark, type RunStory } from "./run-story.js";
import { runContext, slowerThanUsual } from "./run-context.js";
import type { TaskRun } from "./types.js";

test("run story", () => {
    function assert(cond: boolean, msg: string) {
        if (!cond) throw new Error(msg);
    }

    let counter = 100;
    const run = (over: Partial<TaskRun> = {}): TaskRun => ({
        id: `r${counter}`,
        taskCounter: counter++,
        runnerId: "dev",
        status: "ok",
        trigger: "schedule",
        duration: 40_000,
        startedAt: new Date(0),
        hasStarted: true,
        ...over,
    });
    const story = (over: Partial<TaskRun>, ctx = {}): RunStory => runStory(run(over), ctx);
    const says = (s: RunStory, headline: string, msg: string) =>
        assert(s.headline === headline, `${msg}: headline "${s.headline}", want "${headline}"`);

    // Waiting
    says(
        story({ status: "pending", runnerOnline: false, hasStarted: false }),
        "Waiting for runner",
        "offline",
    );
    says(story({ status: "pending", runnerOnline: true, hasStarted: false }), "Queued", "queued");
    assert(story({ status: "pending", hasStarted: false }).body === "waiting", "pending waits");
    assert(
        story({ status: "pending", hasStarted: false }).stop?.label === "Cancel",
        "pending cancels",
    );
    assert(
        story({ status: "dispatched", ackAttempts: 1, hasStarted: false }).why!.includes(
            "try 2 of 3",
        ),
        "re-dispatch counted",
    );

    // Active
    assert(story({ status: "running" }).stop?.label === "Stop", "running stops");
    assert(story({ status: "stopping" }).stop === null, "no second stop");
    assert(story({ status: "stopping" }).headline === "Stopping after", "stopping headline");

    // Ended after running
    says(story({ status: "ok" }), "Succeeded in", "ok");
    says(story({ status: "err", exitCode: 127 }), "Failed after", "err");
    assert(story({ status: "err", exitCode: 127 }).why === "Command not found.", "exit meaning");
    assert(story({ status: "err", signal: "SIGKILL" }).why === "Killed by SIGKILL.", "signal name");
    assert(story({ status: "err", exitCode: 1 }).quote, "failure quotes the log");
    says(
        story({ status: "err", exitCode: 3, isFailure: false }),
        "Exited with code 3 after",
        "excused",
    );
    assert(
        story({ status: "err", exitCode: 3, isFailure: false }).tone === "calm",
        "excused is calm",
    );
    // isFailure decides the status: a forgiven exit is ok, and still says how it ended.
    says(
        story({ status: "ok", exitCode: 3, isFailure: false }),
        "Succeeded: exited with code 3 after",
        "forgiven ok",
    );
    // A finished run's headline leads with the runs list's word for it.
    says(story({ status: "err", endReason: "rejected" }), "Failed: rejected by runner", "rejected");
    says(story({ status: "ok", exitCode: 0, isFailure: false }), "Succeeded in", "plain ok");
    assert(
        story({ status: "err", exitCode: 0, isFailure: true }).why!.includes("failure rules"),
        "clean exit counted as failure explains itself",
    );
    assert(
        story({ status: "timeout" }, { timeoutMs: 300_000 }).why!.includes("5m"),
        "names the limit",
    );
    says(story({ status: "crashed", endReason: "timeout" }), "Crashed: no result after", "reaped");
    const lost = story({ status: "crashed", endReason: "connection-lost" });
    says(lost, "Crashed: lost contact after", "lost contact");
    assert(lost.tone === "warn" && lost.stop !== null, "lost contact can still be stopped");
    says(
        story({ status: "err", endReason: "start-failed" }),
        "Failed: couldn't start",
        "start failed",
    );
    says(
        story({ status: "err", endReason: "start-failed", exitCode: 0 }, { service: true }),
        "Failed: exited too soon",
        "service exiting 0 before healthy",
    );
    assert(
        story({ status: "err", endReason: "log-overflow" }).why!.includes("log size"),
        "overflow",
    );
    assert(
        story({ status: "stopped", endReason: "daemon-stopped" }).why!.includes("shut down"),
        "shutdown",
    );
    assert(
        story({ status: "stopped", endReason: "abandoned" }).tone === "warn",
        "unconfirmed stop",
    );
    assert(
        story({ status: "stopped", stoppedBy: "Ann" }).why === undefined,
        "stopped by hand says no more",
    );

    // Never ran
    const cancelled = story({ status: "stopped", endReason: "manual-stop", hasStarted: false });
    says(cancelled, "Stopped: cancelled before it started", "cancelled");
    assert(cancelled.body === "never-ran" && cancelled.rerun, "cancelled offers rerun");
    says(
        story({ status: "err", endReason: "dispatch-timeout", hasStarted: false }),
        "Failed: never started",
        "unacked",
    );
    assert(
        story({ status: "err", endReason: "rejected" }).why!.endsWith("didn't say why."),
        "rejected without a message",
    );
    assert(
        story({ status: "err", endReason: "rejected" }, { detail: "unknown task" }).why!.includes(
            "unknown task",
        ),
        "quotes the rejection",
    );
    says(
        story({ status: "crashed", endReason: "abandoned", hasStarted: false }),
        "Crashed: gave up waiting",
        "gave up",
    );
    for (const reason of [
        "concurrency-limit",
        "queue-limit",
        "task-disabled",
        "superseded",
        "missed",
        "dst-skipped",
    ]) {
        const s = story({ status: "skip", endReason: reason, hasStarted: false });
        assert(
            s.body === "never-ran" && !!s.why && !s.why.includes(reason),
            `skip ${reason} explained`,
        );
    }
    assert(runNeverStarted(run({ status: "skip", hasStarted: false })), "skip loads no log");
    assert(!runNeverStarted(run({ status: "err", exitCode: 1 })), "a failure loads its log");

    // Services never offer Rerun.
    assert(!story({ status: "err" }, { service: true }).rerun, "service rerun");

    // Every status x reason x started: a headline, no raw reason code, no 0s
    // clock for a run that never ran.
    const reasons = [
        "",
        "queue-limit",
        "concurrency-limit",
        "connection-lost",
        "manual-stop",
        "timeout",
        "abandoned",
        "dispatch-timeout",
        "rejected",
        "superseded",
        "task-disabled",
        "start-failed",
        "crashed",
        "log-overflow",
        "unhealthy",
        "out-of-memory",
        "daemon-stopped",
        "missed",
        "dst-skipped",
        "brand-new",
    ];
    for (const status of STATION_RUN_STATUSES)
        for (const endReason of reasons)
            for (const hasStarted of [true, false]) {
                const s = story({ status, endReason, hasStarted });
                const label = `${status}/${endReason}/${hasStarted}`;
                assert(!!s.headline, `${label}: headline`);
                assert(
                    !s.why || !s.why.includes(endReason) || endReason === "",
                    `${label}: raw reason in "${s.why}"`,
                );
                if (!hasStarted)
                    assert(s.clock !== "run", `${label}: run clock on a run that never ran`);
                if (!s.clock)
                    assert(
                        !/ (after|in|for)$/.test(s.headline),
                        `${label}: dangling "${s.headline}"`,
                    );
            }

    // Context
    const ok = (n: number, d = 40_000) => run({ taskCounter: n, id: `c${n}`, duration: d });
    const bad = (n: number) => run({ taskCounter: n, id: `c${n}`, status: "err", exitCode: 1 });
    let ctx = runContext(bad(10), [ok(7), ok(8), ok(9), bad(10), ok(11)]);
    assert(ctx.prev?.taskCounter === 9 && ctx.next?.taskCounter === 11, "neighbours");
    assert(ctx.streak === "First failure after 3+ successes", `first failure: ${ctx.streak}`);
    assert(ctx.newer?.label === "#11 succeeded", `newer: ${ctx.newer?.label}`);
    assert(ctx.usualMs === 40_000, "usual");
    assert(runContext(bad(10), [bad(11)]).newer === null, "a later failure isn't news");
    const lostRun = run({
        taskCounter: 9,
        id: "c9",
        status: "crashed",
        endReason: "connection-lost",
    });
    assert(
        runContext(bad(10), [bad(8), lostRun], true).streak === "2nd failure in a row",
        "lost contact isn't a failure",
    );
    ctx = runContext(bad(10), [ok(7), bad(8), bad(9)], true);
    assert(ctx.streak === "3rd failure in a row", `streak: ${ctx.streak}`);
    ctx = runContext(ok(10), [ok(7), bad(8), bad(9)], true);
    assert(ctx.streak === "Back to normal after 2 failures", `recovered: ${ctx.streak}`);
    ctx = runContext(ok(10), [ok(9)]);
    assert(ctx.streak === null && ctx.usualMs === null, "too little history says nothing");
    assert(runContext(bad(10), [bad(9)], false, true).streak === null, "no streaks for services");
    assert(slowerThanUsual(90_000, 40_000) && !slowerThanUsual(45_000, 40_000), "slower");
    assert(!slowerThanUsual(4_000, 1_000), "a few seconds is never slow");

    assert(
        runTitleMark({ status: "crashed", endReason: "connection-lost" }) === "?",
        "lost-contact mark",
    );
    assert(runTitleMark({ status: "err", isFailure: false }) === "✓", "forgiven mark");
    assert(
        story({ status: "crashed", exitCode: -2, endReason: "crashed" }).headline ===
            "Crashed after",
        "crash headline",
    );
});
