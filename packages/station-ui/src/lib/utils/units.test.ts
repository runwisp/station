import { expect, test } from "bun:test";
import { DURATION_UNITS, fitUnit } from "./units.js";

const { seconds, minutes, hours, days } = DURATION_UNITS;
const units = Object.entries(DURATION_UNITS)
    .slice(0, 4)
    .map(([label, value]) => ({ label, value }));

test("a value reads in the largest unit that keeps it whole", () => {
    for (const [value, unit] of [
        [hours, hours],
        [90 * minutes, minutes],
        [48 * hours, days],
        [90 * seconds, seconds],
        [500, seconds],
    ])
        expect(fitUnit(value!, units, minutes)).toBe(unit!);
});

test("0 keeps the unit on screen", () => {
    expect(fitUnit(0, units, minutes)).toBe(minutes);
});
