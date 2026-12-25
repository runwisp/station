import { test } from "bun:test";
import { failuresProblem, invalidCode, parseFailures, serializeFailures } from "./failures.js";

test("failure rules", () => {
    const eq = (a: unknown, b: unknown) => {
        if (JSON.stringify(a) !== JSON.stringify(b))
            throw new Error(`${JSON.stringify(a)} !== ${JSON.stringify(b)}`);
    };

    // Unset = built-in default.
    const def = parseFailures(null);
    eq(def.exit, "any");
    eq(def.reasons, [
        "timeout",
        "crashed",
        "log_overflow",
        "start_failed",
        "unhealthy",
        "out_of_memory",
        "missed",
    ]);

    // An empty list = nothing fails.
    const none = parseFailures([]);
    eq(none.exit, "ignore");
    eq(none.reasons, []);

    // Deltas adjust the default.
    const d = parseFailures(["-failed", "+1-23", "+stopped", "-missed", "+output:ERR"]);
    eq(d.exit, "codes");
    eq(d.codes, "1-23");
    eq(d.reasons.includes("stopped") && !d.reasons.includes("missed"), true);
    eq(d.patterns, ["ERR"]);

    // Bare list replaces it, and round-trips.
    const bare = ["timeout", "42", "output:(?i)fatal"];
    const b = parseFailures(bare);
    eq(b.exit, "codes");
    eq(serializeFailures(b), ["42", "timeout", "output:(?i)fatal"]);

    // Nothing checked is the empty list (nothing fails), not null (default).
    eq(serializeFailures({ reasons: [], exit: "ignore", codes: "", patterns: [" "] }), []);

    eq(invalidCode("1, 3-5 255"), undefined);
    eq(invalidCode("1 0"), "0");
    eq(invalidCode("9-3"), "9-3");
    eq(invalidCode("abc"), "abc");

    // "Only some codes fail" without codes isn't "codes don't matter": it
    // stays as picked and holds back the save.
    const blank = serializeFailures({
        reasons: ["timeout"],
        exit: "codes",
        codes: " ",
        patterns: [],
    });
    eq(parseFailures(blank).exit, "codes");
    eq(failuresProblem(blank), "What counts as a failure: Enter the exit codes that fail");
    eq(failuresProblem(["1-3", "timeout"]), null);
    eq(failuresProblem([]), null);
    eq(failuresProblem(null), null);
});
