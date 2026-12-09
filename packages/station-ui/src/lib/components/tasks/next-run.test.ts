import { expect, test } from "bun:test";
import { latestCopyRun, soonestCopyRun } from "./next-run.js";

const d = (h: number) => new Date(Date.UTC(2026, 0, 1, h));

test("the picked runners' newest last run and soonest enabled next run", () => {
    const copies = [
        { id: "a", runnerId: "web-1", lastRunAt: d(1), nextRunAt: d(9), nextRunTimezone: "UTC" },
        { id: "b", runnerId: "web-2", lastRunAt: d(3), nextRunAt: d(5), enabled: false },
        { id: "c", runnerId: "web-3", lastRunAt: null, nextRunAt: d(7), nextRunTimezone: "CET" },
    ];
    expect(latestCopyRun(copies)).toEqual(d(3));
    expect(soonestCopyRun(copies)).toEqual({ at: d(7), zone: "CET" });
    expect(latestCopyRun([])).toBeNull();
    expect(soonestCopyRun([copies[1]])).toBeNull();
});
