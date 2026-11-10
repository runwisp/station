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
    assert(
        story({ status: "timeout" }, { timeoutMs: 300_000 }).why!.includes("5m"),
        "names the limit",
    );
    says(story({ status: "crashed", endReason: "timeout" }), "No result after", "reaped");
    const lost = story({ status: "crashed", endReason: "connection-lost" });
    says(lost, "Lost contact after", "lost contact");
    assert(lost.tone === "warn" && lost.stop !== null, "lost contact can still be stopped");
    says(story({ status: "err", endReason: "start-failed" }), "Couldn't start", "start failed");
    says(
        story({ status: "err", endReason: "start-failed", exitCode: 0 }, { service: true }),
        "Exited too soon",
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
    says(cancelled, "Cancelled before it started", "cancelled");
    assert(cancelled.body === "never-ran" && cancelled.rerun, "cancelled offers rerun");
    says(
        story({ status: "err", endReason: "dispatch-timeout", hasStarted: false }),
        "Never started",
        "unacked",
    );
    assert(
        story({ status: "err", endReason: "rejected" }).why === "It didn't say why.",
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
        "Gave up waiting",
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

