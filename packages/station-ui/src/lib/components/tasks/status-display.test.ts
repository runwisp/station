import { test } from "bun:test";
import {
    serviceActions,
    serviceCrashLoop,
    serviceListState,
    signalLabel,
} from "./status-display.js";
import type { ServiceStatus } from "./types.js";

test("service status display", () => {
    const now = Date.now();
    const svc = (
        restartCount: number,
        lastExitCode: number | null,
        state = "running",
        startFails?: number,
    ) =>
        ({
            taskId: "t",
            state: "running",
            desiredInstances: 1,
            runningInstances: 1,
            reportedAt: new Date(now),
            instances: [
                {
                    index: 0,
                    state,
                    pid: null,
                    startedAt: new Date(now - 1000),
                    restartCount,
                    startFails,
                    lastExitCode,
                },
            ],
        }) as ServiceStatus;

    function assert(cond: boolean, msg: string) {
        if (!cond) throw new Error(msg);
    }

    assert(serviceCrashLoop(svc(1, -1), now) === null, "a manual restart is not a crash");
    assert(
        serviceCrashLoop(svc(2, -1, "restarting"), now) === null,
        "two quick restarts are not a crash",
    );
    assert(serviceCrashLoop(svc(4, -1), now) === null, "manual restarts in a row are not a crash");
    assert(
        serviceCrashLoop(svc(3, -1, "restarting"), now) !== null,
        "a signal-kill restart loop is",
    );
    assert(serviceCrashLoop(svc(1, 2), now) !== null, "a non-zero exit is a crash");
    assert(
        serviceCrashLoop(svc(1, 0, "restarting"), now) !== null,
        "restarting after exit 0 still flags",
    );
    assert(serviceCrashLoop(svc(0, null), now) === null, "a healthy instance is fine");
    // A daemon that reports startFails decides it, whatever the exit code says.
    assert(
        serviceCrashLoop(svc(5, 1, "running", 0), now) === null,
        "no failed starts: not a crash",
    );
    assert(
        serviceCrashLoop(svc(0, null, "restarting", 0), now) === null,
        "a manual restart is not",
    );
    assert(serviceCrashLoop(svc(5, -1, "running", 2), now)?.restarts === 2, "failed starts are");
    assert(
        serviceListState(svc(2, 0, "running", 2)).label === "Exits too soon",
        "exit 0 isn't a crash",
    );
    assert(serviceListState(svc(2, 1, "running", 2)).label === "Crashing", "non-zero exit is");

    const rollup = (state: ServiceStatus["state"], running: number, desired = 2) =>
        ({
            ...svc(0, null),
            state,
            runningInstances: running,
            desiredInstances: desired,
        }) as ServiceStatus;
    const acts = (st: ServiceStatus | null, desired?: "running" | "stopped") =>
        serviceActions(st, desired).join(",");
    assert(acts(rollup("running", 2)) === "restart,stop", "all up: restart and stop");
    assert(acts(rollup("degraded", 1)) === "start,restart,stop", "partly up: all three");
    assert(acts(rollup("stopped", 0), "stopped") === "start", "stopped: start only");
    assert(
        acts(rollup("degraded", 0), "running") === "start,stop",
        "crash loop, none up: stop too",
    );
    assert(acts(rollup("fatal", 0), "running") === "start,stop", "fatal: start, or stop for good");
    assert(acts(rollup("fatal", 0), "stopped") === "start", "fatal and stopped by hand: start");
    assert(acts(null, "running") === "stop", "offline, wanted up: stop");
    assert(acts(null, "stopped") === "start", "offline, stopped by hand: start");
});

test("signal label", () => {
    if (signalLabel(9) !== "SIGKILL (9)") throw new Error(signalLabel(9));
    if (signalLabel(10) !== "signal 10") throw new Error(signalLabel(10));
});
