import { test } from "bun:test";
import { lineBlocks, termPattern, widenQuery } from "./search-view.js";

test("search view", () => {
    function equal(got: unknown, want: unknown, what: string) {
        if (JSON.stringify(got) !== JSON.stringify(want)) {
            throw new Error(`${what}: got ${JSON.stringify(got)}, want ${JSON.stringify(want)}`);
        }
    }

    function marks(q: string, line: string, caseSensitive = false): string[] {
        const re = termPattern(q, caseSensitive);
        return re ? [...line.matchAll(re)].map((m) => m[0]) : [];
    }

    equal(
        marks("*Exception", "RuntimeException at ExceptionHandler"),
        ["Exception", "Exception"],
        "leading *",
    );
    equal(marks("Gate*Cli", "at GatewayClient, NoGatewayClient"), ["GatewayCli"], "* runs on");
    equal(
        marks("status*error", "status: 500 internal error"),
        ["status: 500 internal error"],
        "inner *",
    );
    equal(marks("a1b2c3d*", "commit a1b2c3d4e5f, not xa1b2c3d"), ["a1b2c3d"], "trailing *");
    equal(marks("timeout", "timeouts, timeout. Timeout"), ["timeout", "Timeout"], "whole words");
    equal(marks("timeout", "timeout Timeout", true), ["timeout"], "case-sensitive");
    equal(
        marks('"connection refused"', "dial: connection refused"),
        ["connection refused"],
        "phrase",
    );
    equal(marks("disk full", "full disk"), ["full", "disk"], "every term");
    equal(marks("a\\*b", "a*b ab"), ["a*b"], "escaped *");
    equal(marks("-v1.2", "run -v1.2 now"), ["-v1.2"], "non-word edge is not anchored");
    equal(termPattern("* **", false), null, "stars only");

    equal(widenQuery("cepti"), "*cepti*", "widen a word");
    equal(
        widenQuery('Gate*Cli "conn refused" *Ex x*'),
        '*Gate*Cli* *"conn refused"* *Ex* *x*',
        "widen each term",
    );
    equal(widenQuery("*a* *b*"), null, "already open");
    equal(widenQuery("price\\*"), "*price\\**", "escaped * is a literal");
    equal(widenQuery("a\\\\*"), "*a\\\\*", "escaped backslash, then *");
    equal(widenQuery("x".repeat(255)), null, "past 256 bytes");

    const line = (n: number) => ({ n, stream: "stdout", text: `l${String(n)}` });
    const blocks = lineBlocks([
        { line: line(5), before: [line(3), line(4)], after: [line(6), line(7)] },
        { line: line(7), before: [line(5), line(6)], after: [line(8), line(9)] },
        { line: line(20), before: [line(19)], after: [] },
    ]);
    equal(
        blocks.map((b) => b.map((l) => (l.hit ? `*${String(l.n)}` : l.n))),
        [
            [3, 4, "*5", 6, "*7", 8, 9],
            [19, "*20"],
        ],
        "context merges into blocks",
    );
});
