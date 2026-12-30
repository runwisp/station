import { test } from "bun:test";
import { RunTail } from "./run-tail.js";

test("RunTail", () => {
    function equal(got: unknown, want: unknown, what = "") {
        if (got !== want) throw new Error(`${what}: got ${String(got)}, want ${String(want)}`);
    }

    const t = new RunTail();
    t.note({
        lines: {
            40: "start",
            41: "[ERR] \x1b[31mPermission denied\x1b[0m",
            42: "aborting",
            43: "[SYSTEM] Exited 1 after 2s",
            44: "",
        },
        sizeLines: 45,
        finished: true,
    });
    equal(t.last, "Permission denied", "prefers the last stderr line");

    t.reset();
    t.note({ lines: { 0: "[ERR] old warning", 99: "done" }, sizeLines: 100, finished: true });
    equal(t.last, "done", "ignores lines far from the end, falls back to last output");

    t.reset();
    t.note({ lines: { 0: "[ERR] boom", 1: "done" }, sizeLines: 2, finished: true });
    equal(t.last, null, "a log that fits on screen isn't quoted");

    t.reset();
    t.note({ lines: { 98: "[ERR] boom", 99: "[OUT] [ERR] printed" }, sizeLines: 100, finished: true });
    equal(t.last, "boom", "a line of output that looks like stderr isn't");

    t.reset();
    equal(t.last, null);
});
