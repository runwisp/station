import { expect, test } from "bun:test";
import { crashingServices, foldByRunner, groupFailures } from "./triage.js";

test("groupFailures counts a task's failures and notes one that never started", () => {
    const run = (id: string, taskId: string, over = {}) =>
        ({
            id,
            taskId,
            runnerId: "web-1",
            status: "crashed",
            createdAt: "2026-01-01T00:00:00Z",
            ...over,
        }) as Parameters<typeof groupFailures>[0][number];
    const rows = groupFailures([
        run("r3", "a", { endReason: "abandoned" }),
        run("r2", "b", { startedAt: "2026-01-01T00:00:01Z" }),
        run("r1", "a", { startedAt: "2026-01-01T00:00:01Z" }),
        // Not failures on the run page either: lost contact, allowed exit code.
        run("r0", "a", { endReason: "connection-lost" }),
        run("r-1", "a", { status: "err", isFailure: false }),
    ]);
    expect(rows.map((r) => [r.id, r.count, r.neverStarted])).toEqual([
        ["r3", 2, true],
        ["r2", 1, false],
    ]);
});

test("crashingServices lists crash loops and fatal services only", () => {
    const service = (id: string, state: string, instance?: object) =>
        ({
            id,
            runnerId: "web-1",
            displayName: id,
            serviceStatus: state && {
                taskId: id,
                state,
                desiredInstances: 1,
                runningInstances: 1,
                reportedAt: "2026-01-01T00:00:00Z",
                instances: instance
                    ? [{ index: 0, state: "running", restartCount: 9, ...instance }]
                    : [],
            },
        }) as unknown as Parameters<typeof crashingServices>[0][number];
    const rows = crashingServices([
        service("healthy", "running", { startFails: 0 }),
        service("offline", ""),
        service("stopped", "stopped", { startFails: 3, lastExitCode: 1 }),
        service("quits", "running", { startFails: 1, lastExitCode: 0 }),
        service("crashes", "running", { startFails: 3, lastExitCode: 1 }),
        service("gave-up", "fatal"),
    ]);
    expect(rows.map((r) => [r.taskId, r.label, r.detail])).toEqual([
        ["quits", "Exits too soon", "1 failed start · exit 0"],
        ["crashes", "Crashing", "3 failed starts in a row · exit 1"],
        ["gave-up", "Fatal", ""],
    ]);
});

test("foldByRunner folds a runner with more than two tasks in trouble", () => {
    const on = (runnerId: string, name: string) => ({ runnerId, name, taskId: name }) as never;
    const { runners, crashing, failures } = foldByRunner(
        [on("web-1", "a"), on("web-2", "b")],
        [
            on("web-1", "c"),
            on("web-1", "d"),
            on("web-2", "e"),
            ...["f", "g", "h"].map((n) => on("db", n)),
        ],
    );
    expect(runners).toEqual([
        { runnerId: "web-1", names: ["a", "c", "d"], href: "/tasks?runner=web-1" },
        { runnerId: "db", names: ["f", "g", "h"], href: "/tasks?runner=db&status=failing" },
    ]);
    expect([...crashing, ...failures].map((t) => t.name)).toEqual(["b", "e"]);
});
