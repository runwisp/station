import { describe, expect, test } from "bun:test";
import { bulkSkips } from "./bulk-skips";

describe("bulkSkips", () => {
    test("groups the skipped runs by reason, named by their rows", () => {
        const runs = [
            { id: "a", taskCounter: 12, taskDisplayName: "backup" },
            { id: "b", taskCounter: 13, taskDisplayName: "backup" },
        ];
        const results = [
            { runId: "a", outcome: "skipped", reason: "still running" },
            { runId: "ok1", outcome: "ok" },
            { runId: "b", outcome: "skipped", reason: "still running" },
            { runId: "01HZZZZZZZZZZZZZZZZZABCDEFGH", outcome: "not_found" },
        ];
        expect(bulkSkips(results, runs)).toBe(
            "backup #12 and backup #13: still running. #ABCDEFGH: not found.",
        );
    });
});
