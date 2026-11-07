import { test } from "bun:test";
import { foldRuns } from "./fold.js";

test("foldRuns", () => {
    const eq = (a: unknown, b: unknown) => {
        if (JSON.stringify(a) !== JSON.stringify(b))
            throw new Error(`${JSON.stringify(a)} !== ${JSON.stringify(b)}`);
    };
    const r = (taskId: string, status: string) => ({ taskId, status });
    // Each fold as "task:status×size".
    const shape = (runs: ReturnType<typeof r>[]) =>
        foldRuns(runs).map((f) => `${f.head.taskId}:${f.head.status}×${f.rest.length + 1}`);

    // Back-to-back successes of one task fold.
    eq(shape([r("a", "success"), r("a", "success"), r("a", "success")]), ["a:success×3"]);
    // A failure breaks the streak and keeps its own row.
    eq(shape([r("a", "success"), r("a", "failed"), r("a", "success"), r("a", "success")]), [
        "a:success×1",
        "a:failed×1",
        "a:success×2",
    ]);
    // Failures never fold, even back to back.
    eq(shape([r("a", "failed"), r("a", "failed")]), ["a:failed×1", "a:failed×1"]);
    // Another task in between doesn't break the streak.
    eq(shape([r("a", "success"), r("b", "success"), r("a", "success"), r("b", "success")]), [
        "a:success×2",
        "b:success×2",
    ]);
    // Another task's failure doesn't either; the task's own queued run does.
    eq(shape([r("a", "success"), r("b", "failed"), r("a", "success"), r("a", "pending")]), [
        "a:success×2",
        "b:failed×1",
        "a:pending×1",
    ]);
    eq(shape([r("a", "pending"), r("a", "success"), r("b", "success"), r("a", "success")]), [
        "a:pending×1",
        "a:success×2",
        "b:success×1",
    ]);
    eq(shape([]), []);
});
