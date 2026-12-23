// A type, not an interface: only a type fits Select's options.
export type Unit = {
    /** How many base units (bytes, milliseconds…) one of it is. */
    value: number;
    label: string;
};

/**
 * The unit a value reads best in: the largest that leaves a whole number,
 * else the smallest (500 ms is 0.5 seconds). 0 is 0 in any unit, so it keeps
 * the current one. units go smallest first.
 */
export function fitUnit(value: number, units: Unit[], current: number): number {
    if (value === 0) return current;
    return (units.findLast((u) => value % u.value === 0) ?? units[0]!).value;
}

const DAY = 86_400_000;

/** Duration units in milliseconds, smallest first. A year is 365 days. */
export const DURATION_UNITS = {
    seconds: 1000,
    minutes: 60_000,
    hours: 3_600_000,
    days: DAY,
    weeks: 7 * DAY,
    years: 365 * DAY,
} as const;

export type DurationUnit = keyof typeof DURATION_UNITS;
