import type { Task, TaskSchedule } from "./types.js";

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
