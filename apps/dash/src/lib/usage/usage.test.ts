import { expect, test } from "bun:test";
import { ceilUse, change, formatChange, formatShare, formatUse, rollingMedian } from "./usage.js";

const H = 3_600_000;

test("figures read in the unit they fit", () => {
    expect(formatUse(1416 * H, "cpu")).toBe("1,416h");
    expect(formatUse(72 * 60_000, "cpu")).toBe("1h 12m");
    expect(formatUse(320.4, "cpu")).toBe("320ms");
    expect(formatUse(3600 * 1024 * 1024 * 820, "memory")).toBe("820 GB·h");
    expect(formatUse(3600 * 1024 * 6, "memory")).toBe("6 MB·h");
    expect(formatUse(2.5 * 1024 * 1024, "peak")).toBe("2.5 GB");
});

test("the top gridline is round in that unit", () => {
    expect(ceilUse(3.2 * H, "cpu")).toBe(4 * H);
    expect(ceilUse(70_000, "cpu")).toBe(90_000);
    expect(ceilUse(0, "cpu")).toBe(1);
    expect(formatUse(ceilUse(5.9 * 1024 * 1024, "peak"), "peak")).toBe("6 GB");
    expect(formatUse(ceilUse(3600 * 1024 * 130, "memory"), "memory")).toBe("150 MB·h");
});

test("a change without a full period before is unknown, not zero", () => {
    expect(formatChange(change(5, undefined))).toBe("-");
    expect(formatChange(change(5, 0))).toBe("new");
    expect(formatChange(change(0, 0))).toBe("same");
    expect(formatChange(change(117, 100))).toBe("▲ 17%");
    expect(formatChange(change(88, 100))).toBe("▼ 12%");
    expect(formatChange(change(1200, 100))).toBe("▲ 12×");
});

test("shares never round something down to nothing", () => {
    expect(formatShare(1, 1000)).toBe("<1%");
    expect(formatShare(0, 1000)).toBe("0%");
    expect(formatShare(1, 0)).toBe("-");
});

test("one odd run doesn't move the usual", () => {
    expect(rollingMedian([1, 1, 90, 1, 1], 2)).toEqual([1, 1, 1, 1, 1]);
    expect(rollingMedian([2, 4])).toEqual([3, 3]);
});
