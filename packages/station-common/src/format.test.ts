/// <reference types="bun" />
import { describe, expect, test } from "bun:test";
import { formatRunTime, nameList } from "./format.js";

describe("formatRunTime", () => {
  const now = new Date(2026, 11, 8, 15, 0, 0);
  test("today shows only the clock, with seconds", () => {
    const s = formatRunTime(new Date(2026, 11, 8, 9, 5, 7), now);
    expect(s).toContain("07");
    expect(s).not.toContain("8");
  });
  test("earlier this year adds the day, not the year", () => {
    const s = formatRunTime(new Date(2026, 11, 7, 14, 43), now);
    expect(s).toContain("7");
    expect(s).not.toContain("2026");
  });
  test("another year adds the year", () => {
    expect(formatRunTime(new Date(2025, 11, 7, 14, 43), now)).toContain("2025");
  });
});

describe("nameList", () => {
  test("joins a few names", () => {
    expect(nameList([])).toBe("");
    expect(nameList(["a"])).toBe("a");
    expect(nameList(["a", "b", "c"])).toBe("a, b and c");
  });
  test("summarises past max", () => {
    expect(nameList(["a", "b", "c", "d", "e"])).toBe("a, b, c and 2 more");
  });
});
