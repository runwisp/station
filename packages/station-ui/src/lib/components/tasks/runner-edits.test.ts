import { describe, expect, test } from "bun:test";
import {
    applyForm,
    groupsOf,
    pendingOf,
    prune,
    setValue,
    type Edits,
    type Saved,
} from "./runner-edits.js";
import type { FieldValues } from "./runner-edits.js";

const form = (over: Partial<FieldValues> = {}) =>
    ({
        name: "deploy-check",
        timeout: 30_000,
        env: undefined,
        schedules: [],
        ...over,
    }) as FieldValues;

const scenario = (): Saved => ({
    "web-1": form(),
    "web-2": form(),
    "web-3": form({ timeout: 60_000 }),
    "web-4": form({ timeout: 60_000 }),
});

describe("runner edits", () => {
    test("an edit goes to the selected runners only, and stays there", () => {
        const saved = scenario();
        const edits: Edits = {};
        applyForm(saved, edits, ["web-1", "web-2"], "web-1", form({ timeout: 45_000 }));
        expect(edits).toEqual({ "web-1": { timeout: 45_000 }, "web-2": { timeout: 45_000 } });
        // Selecting web-3 too and editing another field leaves the timeouts alone.
        applyForm(
            saved,
            edits,
            ["web-1", "web-2", "web-3"],
            "web-1",
            form({ timeout: 45_000, description: "x" }),
        );
        expect(edits["web-3"]).toEqual({ description: "x" });
        expect(edits["web-1"]).toEqual({ timeout: 45_000, description: "x" });
    });

    test("back at the saved value is no edit", () => {
        const saved = scenario();
        const edits: Edits = {};
        setValue(saved, edits, "timeout", ["web-1", "web-3"], 60_000);
        expect(edits).toEqual({ "web-1": { timeout: 60_000 } });
        setValue(saved, edits, "timeout", ["web-1"], 30_000);
        expect(edits).toEqual({});
    });

    test("schedules compare without their ids", () => {
        const s = (id: string) => ({ id, cron: "0 * * * *", timezone: "UTC", enabled: true });
        const saved: Saved = { a: form({ schedules: [s("1")] }), b: form({ schedules: [s("2")] }) };
        expect(groupsOf(saved, {}, ["schedules"], ["a", "b"])).toHaveLength(1);
    });

    test("groups and pending lines", () => {
        const saved = scenario();
        const edits: Edits = {};
        setValue(saved, edits, "timeout", ["web-1", "web-2"], 45_000);
        const groups = groupsOf(saved, edits, ["timeout"], ["web-1", "web-2", "web-3", "web-4"]);
        expect(groups.map((g) => [g.values[0], g.runners, g.edited])).toEqual([
            [45_000, ["web-1", "web-2"], true],
            [60_000, ["web-3", "web-4"], false],
        ]);
        expect(pendingOf(edits)).toEqual([
            { key: "timeout", value: 45_000, runners: ["web-1", "web-2"] },
        ]);
    });

    test("a load that saved the edit prunes it", () => {
        const saved = scenario();
        const edits: Edits = {};
        setValue(saved, edits, "timeout", ["web-1"], 45_000);
        saved["web-1"] = form({ timeout: 45_000 });
        prune(saved, edits);
        expect(edits).toEqual({});
    });
});
