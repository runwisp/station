import { humanizeCron } from "@runwisp/ui/components/dashboard/cron-format.js";
import type { Ping } from "./checkins.js";

/** The names crontabs give common schedules, as the five fields they stand for. */
export const MACROS: Record<string, string> = {
    "@hourly": "0 * * * *",
    "@daily": "0 0 * * *",
    "@midnight": "0 0 * * *",
    "@weekly": "0 0 * * 0",
    "@monthly": "0 0 1 * *",
    "@yearly": "0 0 1 1 *",
    "@annually": "0 0 1 1 *",
};

export const browserZone = () => Intl.DateTimeFormat().resolvedOptions().timeZone || "UTC";

export function validCron(cron: string): boolean {
    return /^\S+(\s+\S+){4,5}$/.test(cron.trim()) && humanizeCron(cron).isHumanized;
}

/** Milliseconds of "@every 1h30m0s", or 0 for a cron expression. */
export function everyMs(cron: string): number {
    const m = /^@every (?:(\d+)h)?(?:(\d+)m)?(?:(\d+)s)?$/.exec(cron);
    return m ? (Number(m[1] ?? 0) * 3600 + Number(m[2] ?? 0) * 60 + Number(m[3] ?? 0)) * 1000 : 0;
}

/** The schedule in words: "Every 2 hours", "At 03:00", "No schedule". */
export function scheduleText(cron: string): string {
    if (!cron) return "No schedule";
    const ms = everyMs(cron);
    for (const [size, one, many] of [
        [86_400_000, "day", "days"],
        [3_600_000, "hour", "hours"],
        [60_000, "minute", "minutes"],
    ] as const) {
        if (ms >= size && ms % size === 0)
            return ms === size ? `Every ${one}` : `Every ${ms / size} ${many}`;
    }
    return humanizeCron(MACROS[cron] ?? cron).humanized;
}

/** What the schedule control edits: Settings and setup share it. */
export type ScheduleForm = {
    mode: "every" | "cron" | "none";
    every: number | null; // ms
    cron: string;
    timezone: string;
};

export function toForm(cron: string, timezone: string): ScheduleForm {
    const every = everyMs(cron);
    return {
        mode: !cron ? "none" : every ? "every" : "cron",
        every: every || 86_400_000,
        cron: !cron || every ? "0 3 * * *" : cron,
        // A schedule being set is in the zone of whoever sets it.
        timezone: cron && !every ? timezone || "UTC" : browserZone(),
    };
}

export const formValid = (f: ScheduleForm) =>
    f.mode === "cron"
        ? validCron(MACROS[f.cron.trim()] ?? f.cron)
        : f.mode === "none" || (f.every ?? 0) >= 60_000;

/** The form as the API takes it. */
export function fromForm(f: ScheduleForm): { cron: string; timezone: string } {
    if (f.mode === "cron") return { cron: f.cron.trim(), timezone: f.timezone };
    if (f.mode === "none") return { cron: "", timezone: "" };
    const min = Math.round((f.every ?? 0) / 60_000);
    return { cron: `@every ${Math.floor(min / 60)}h${min % 60}m0s`, timezone: "" };
}

const PERIODS = [5, 10, 15, 20, 30, 60, 120, 180, 240, 360, 480, 720, 1440, 10080]; // minutes

/**
 * The cron expression one machine's pings already keep to, in the browser's
 * zone, or "" when they keep to none. Only ever offered, never applied: the
 * odd ping out, like a first test, is ignored. Pings may come up to a tenth of
 * the period after the time, since they come when a job ends.
 */
export function rhythm(pings: Pick<Ping, "at" | "exitCode">[]): string {
    const at = pings
        .filter((p) => p.exitCode !== undefined)
        .map((p) => new Date(p.at))
        .sort((a, b) => a.getTime() - b.getTime());
    if (at.length < 4) return "";
    const gaps = at.slice(1).map((d, i) => (d.getTime() - at[i].getTime()) / 60_000);
    const median = [...gaps].sort((a, b) => a - b)[Math.floor(gaps.length / 2)];
    const period = PERIODS.find((p) => Math.abs(median - p) <= p / 10);
    if (!period) return "";

    const phase = (d: Date) => (d.getDay() * 1440 + d.getHours() * 60 + d.getMinutes()) % period;
    const near = (start: number) =>
        at.filter((d) => (phase(d) - start + period) % period <= period / 10);
    // The earliest time that most pings follow.
    const kept = at.map((d) => near(phase(d))).reduce((a, b) => (b.length > a.length ? b : a));
    if (kept.length < 3 || kept.length < at.length * 0.75) return "";
    const start = at.map(phase).find((p) => near(p).length === kept.length) ?? 0;

    const days = new Set(kept.map((d) => d.getDay()));
    const span = (kept[kept.length - 1].getTime() - kept[0].getTime()) / 60_000;
    const weekdays = period === 1440 && span >= 5 * 1440 && !days.has(0) && !days.has(6);
    // Too many gaps in it: not something to expect every time.
    if (kept.length < (span / period) * (weekdays ? 5 / 7 : 1) * 0.75) return "";

    const step = (first: number, last: number, by: number) =>
        first === 0 ? `*/${by}` : `${first}-${last}/${by}`;
    const min = start % 60;
    if (period < 60) return `${step(start, 59, period)} * * * *`;
    if (period === 60) return `${min} * * * *`;
    const hour = Math.floor(start / 60) % 24;
    if (period < 1440) return `${min} ${step(hour, 23, period / 60)} * * *`;
    return `${min} ${hour} * * ${period === 10080 ? Math.floor(start / 1440) : weekdays ? "1-5" : "*"}`;
}
