import { expect, test } from "bun:test";
import { diffLines, foldDiff, valueLines } from "./diff.js";
import {
    changeText,
    diffGroups,
    restoreMirrors,
    restoreNotes,
    type TaskChangeCopy,
} from "./history.js";

const show = (a: string[], b: string[]) =>
    foldDiff(diffLines(a, b)).map((l) => (l.op === "gap" ? `~${l.text}` : l.op + l.text));
const copy = (runnerId: string, over: Partial<TaskChangeCopy>): TaskChangeCopy => ({
    taskId: runnerId,
    runnerId,
    changed: [],
    restore: [],
    missingSecrets: [],
    keptSecrets: [],
    maskedFields: [],
    missingTargets: [],
    ...over,
});

test("diffLines keeps common lines and pairs the rest", () => {
    expect(show(["a", "b", "c", "d"], ["a", "x", "c", "y", "d"])).toEqual([
        " a",
        "-b",
        "+x",
        " c",
        "+y",
        " d",
    ]);
    expect(show([], ["a"])).toEqual(["+a"]);
    expect(show(["a", "a"], ["a"])).toEqual([" a", "-a"]);
    expect(show(["a"], ["a"])).toEqual([" a"]);
});

test("diffLines rebuilds both sides", () => {
    // A small deterministic generator: many repeated lines stress the pairing.
    let seed = 1;
    const next = () => (seed = (seed * 16807) % 2147483647);
    for (let n = 0; n < 200; n++) {
        const make = () => Array.from({ length: next() % 9 }, () => "abc"[next() % 3]);
        const [a, b] = [make(), make()];
        const d = diffLines(a, b);
        expect(d.filter((l) => l.op !== "+").map((l) => l.text)).toEqual(a);
        expect(d.filter((l) => l.op !== "-").map((l) => l.text)).toEqual(b);
    }
});

test("foldDiff folds what is far from a change", () => {
    const a = Array.from({ length: 20 }, (_, i) => `l${i}`);
    const b = a.with(10, "new");
    expect(show(a, b)).toEqual([
        "~7 unchanged lines",
        " l7",
        " l8",
        " l9",
        "-l10",
        "+new",
        " l11",
        " l12",
        " l13",
        "~6 unchanged lines",
    ]);
});

test("valueLines renders every kind of value", () => {
    expect(valueLines("script", { type: "shell", script: "echo a\necho b", umask: null })).toEqual([
        "script:",
        "  echo a",
        "  echo b",
        "type: shell",
    ]);
    expect(valueLines("env", { B: "", A: "1" })).toEqual(["A: 1", "B: "]);
    expect(
        valueLines("schedules", [
            { cron: "0 3 * * *", timezone: "UTC", enabled: true },
            { cron: "0 4 * * *", enabled: false, inputValues: { A: "1" } },
        ]),
    ).toEqual(["0 3 * * * (UTC)", "0 4 * * * paused", "  inputValues:", "    A: 1"]);
    expect(valueLines("someNewList", [{ b: 1, a: ["x"] }])).toEqual(["- a:", "    - x", "  b: 1"]);
    expect(
        valueLines("triggers", [{ targetTaskId: "t", targetName: "r/b", condition: "always" }]),
    ).toEqual(["r/b (always)"]);
    expect(valueLines("timeout", 90_000)).toEqual(["1m 30s"]);
    expect(valueLines("enabled", false)).toEqual(["off"]);
    expect(valueLines("someNewField", undefined)).toEqual([]);
});

test("diffGroups folds copies whose change reads the same", () => {
    const timeout = (to: number) => [{ field: "timeout", from: 1000, to }];
    const groups = diffGroups(
        [
            copy("a", { changed: timeout(2000) }),
            copy("b", { changed: timeout(3000) }),
            copy("c", { changed: timeout(2000) }),
        ],
        "changed",
    );
    expect(groups.map((g) => g.runnerIds)).toEqual([["a", "c"], ["b"]]);
    expect(groups[0].fields[0].label).toBe("Timeout");
});

test("restoreMirrors", () => {
    const changed = [{ field: "timeout", from: 1, to: 2 }];
    const undo = [{ field: "timeout", from: 2, to: 1 }];
    expect(restoreMirrors([copy("a", { changed, restore: undo })])).toBe(true);
    expect(restoreMirrors([copy("a", { changed, restore: [] })])).toBe(false);
});

test("restoreNotes names later changes a restore undoes", () => {
    const changed = [{ field: "timeout", from: 1, to: 2 }];
    const restore = [
        { field: "timeout", from: 3, to: 1 },
        { field: "env", from: { A: "2" }, to: { A: "1" } },
    ];
    expect(restoreNotes([copy("a", { changed, restore })])).toEqual([
        "Later changes to Environment are undone too.",
    ]);
    expect(
        restoreNotes([copy("a", { missingSecrets: ["K"] }), copy("b", { missingSecrets: ["K"] })]),
    ).toEqual(["Secret K can't be restored. Set the value again."]);
});

test("changeText", () => {
    const base = {
        id: "c",
        at: "",
        runnerIds: [],
        secretsSet: [],
        secretsRemoved: [],
    };
    expect(
        changeText({
            ...base,
            action: "update",
            fields: ["script", "newField"],
            secretsSet: ["KEY"],
        }),
    ).toBe("Changed Script, newField, secret KEY");
    expect(changeText({ ...base, action: "reset", fields: ["timeout"] })).toBe(
        "Reset Timeout to runwisp.toml",
    );
});
