import { describe, expect, test } from "bun:test";
import { deletableCopies, foldTaskRows, offlineRunners } from "./task-rows.js";
import type { TaskRow } from "./types.js";

const row = (o: Partial<TaskRow>): TaskRow =>
    ({
        id: `${o.runnerId}-${o.name ?? "backup"}`,
        name: "backup",
        displayName: o.name ?? "backup",
        group: "",
        description: "",
        runnerId: "r1",
        kind: "task",
        distribution: "load-balanced",
        source: "station",
        enabled: true,
        manualTrigger: true,
        deletedAt: null,
        scheduleSummary: null,
        ...o,
    }) as TaskRow;

describe("foldTaskRows", () => {
    test("folds a task's copies into one row", () => {
        const rows = [
            row({
                runnerId: "r1",
                lastRunAt: new Date(1000),
                lastRunStatus: "ok",
                runnerOnline: false,
            }),
            row({
                runnerId: "r2",
                lastRunAt: new Date(3000),
                lastRunStatus: "err",
                nextRunAt: new Date(9000),
                scheduleSummary: "hourly",
                runnerOnline: true,
            }),
            row({
                runnerId: "r3",
                source: "toml",
                nextRunAt: new Date(5000),
                scheduleSummary: "daily",
                enabled: false,
            }),
            row({ runnerId: "r1", name: "other" }),
        ];
        const out = foldTaskRows(rows, false);
        expect(out.map((r) => r.name)).toEqual(["backup", "other"]);
        const [t] = out;
        expect(t.id).toBe("r1-backup");
        expect(t.copies?.map((c) => c.runnerId)).toEqual(["r1", "r2", "r3"]);
        expect(t.lastRunStatus).toBe("err");
        expect(t.nextRunAt).toEqual(new Date(5000));
        expect(t.scheduleSummary).toBe("daily");
        expect(t.source).toBe("toml");
        expect(t.enabled).toBe(true);
        expect(t.runnerOnline).toBe(true);
        expect(out[1].copies).toBeUndefined();
    });

    test("keeps one row per group under the group order", () => {
        const rows = [row({ runnerId: "r1", group: "a" }), row({ runnerId: "r2", group: "b" })];
        expect(foldTaskRows(rows, true)).toHaveLength(2);
        expect(foldTaskRows(rows, false)).toHaveLength(1);
    });
});

describe("row rules", () => {
    test("only Station and removed copies delete", () => {
        const folded = foldTaskRows(
            [
                row({ runnerId: "r1", source: "toml" }),
                row({ runnerId: "r2", source: "toml", deletedAt: new Date(1) }),
                row({ runnerId: "r3" }),
            ],
            false,
        );
        expect(deletableCopies(folded).map((t) => t.runnerId)).toEqual(["r2", "r3"]);
    });

    test("offline runners are listed once", () => {
        const rows = [
            row({ runnerId: "r1", runnerOnline: false }),
            row({ runnerId: "r1", name: "other", runnerOnline: false }),
            row({ runnerId: "r2", runnerOnline: true }),
            row({ runnerId: "r3" }),
        ];
        expect(offlineRunners(rows)).toEqual(["r1"]);
    });
});
