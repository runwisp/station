import { expect, test } from "bun:test";
import { countError, formProblem } from "./form-problem.js";
import type { TaskEditFields } from "./task-detail-state.js";

test("counts are whole numbers from their least", () => {
    expect(countError("concurrencyLimit", null)).toBeUndefined();
    expect(countError("concurrencyLimit", -1)).toBe("Enter a whole number, 0 or more");
    expect(countError("retentionRuns", 1.5)).toBe("Enter a whole number, 1 or more");
    expect(countError("maxQueueSize", 0)).toBeUndefined();
});

test("the first problem names its setting", () => {
    const form = (over: Partial<TaskEditFields>) => ({ kind: "task", ...over }) as TaskEditFields;
    expect(formProblem(form({}), [])).toBeNull();
    expect(formProblem(form({ retentionRuns: 0 }), [])).toBe(
        "Max runs: Enter a whole number, 1 or more",
    );
});
