import { expect, test } from "bun:test";
import { runHealthLine } from "./run-health.js";

test("run health line", () => {
    const now = new Date("2026-01-02T12:00:00Z");
    expect(
        runHealthLine(
            {
                lastSuccessAt: new Date("2026-01-02T09:00:00Z"),
                successRate: 0.995,
                medianSuccessMs: 100_000,
            },
            now,
        ),
    ).toBe("Last success 3 hours ago · 99% over 7 days · usually 1m 40s");
    expect(runHealthLine({ lastSuccessAt: null, successRate: 0, medianSuccessMs: null }, now)).toBe(
        "0% over 7 days",
    );
    expect(
        runHealthLine({ lastSuccessAt: null, successRate: null, medianSuccessMs: null }, now),
    ).toBe("");
    expect(runHealthLine(null, now)).toBe("");
    // The last run is the success: the page already says when it ran.
    const h = {
        lastSuccessAt: new Date("2026-01-02T09:00:05Z"),
        successRate: 1,
        medianSuccessMs: null,
    };
    expect(runHealthLine(h, now, new Date("2026-01-02T09:00:00Z"))).toBe("100% over 7 days");
    expect(runHealthLine(h, now, new Date("2026-01-02T10:00:00Z"))).toBe(
        "Last success 2 hours ago · 100% over 7 days",
    );
});
