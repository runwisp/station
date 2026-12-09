import type { Task, TaskCopy, TaskSchedule } from "./types.js";

// The task's next scheduled fire: the soonest enabled schedule (the
// single-task read carries it per schedule), with that schedule's zone, else
// the task's own nextRunAt.
export function nextScheduledRun(
    schedules: TaskSchedule[],
    task: Pick<Task, "nextRunAt" | "scheduleTimezone">,
): { at: Date; zone?: string | null } | null {
    let best: { at: Date; zone?: string | null } | null = null;
    for (const s of schedules) {
        if (!s.enabled || s.nextRunAt == null) continue;
        const at = new Date(s.nextRunAt);
        if (!best || at < best.at) best = { at, zone: s.timezone || "UTC" };
    }
    if (!best && task.nextRunAt) best = { at: task.nextRunAt, zone: task.scheduleTimezone };
    return best;
}

// The newest last run of these runners' copies.
export function latestCopyRun(copies: TaskCopy[]): Date | null {
    let best: Date | null = null;
    for (const c of copies) if (c.lastRunAt && (!best || c.lastRunAt > best)) best = c.lastRunAt;
    return best;
}

// The soonest scheduled run of these runners' enabled copies.
export function soonestCopyRun(copies: TaskCopy[]): { at: Date; zone?: string | null } | null {
    let best: { at: Date; zone?: string | null } | null = null;
    for (const c of copies)
        if (c.enabled !== false && c.nextRunAt && (!best || c.nextRunAt < best.at))
            best = { at: c.nextRunAt, zone: c.nextRunTimezone };
    return best;
}

// The clock time of at in timeZone, e.g. "14:30 CET".
export function zonedClock(at: Date, timeZone?: string | null): string {
    const opts: Intl.DateTimeFormatOptions = {
        hour: "2-digit",
        minute: "2-digit",
        hour12: false,
        timeZoneName: "short",
    };
    try {
        return at.toLocaleTimeString([], { ...opts, timeZone: timeZone || undefined });
    } catch {
        // A zone the daemon knows but this browser's Intl doesn't.
        return at.toLocaleTimeString([], opts);
    }
}
