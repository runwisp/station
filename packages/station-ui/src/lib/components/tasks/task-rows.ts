import type { TaskRow } from "./types.js";

/** A list row's copies: itself alone unless it folds several. */
export const copiesOf = (row: TaskRow): TaskRow[] => row.copies ?? [row];

/**
 * Folds one page of the task list into one row per task. The station pages
 * by task, so a task's copies (one per runner) come next to each other; under
 * the group order a task whose runners file it in different groups stays one
 * row per group. A folded row is its first copy with copies set: the newest
 * last run, the soonest next run, enabled and online when some copy is, and
 * a Station task only when every copy is.
 */
export function foldTaskRows(rows: TaskRow[], byGroup: boolean): TaskRow[] {
    const out: TaskRow[] = [];
    let run: TaskRow[] = [];
    const flush = () => {
        if (run.length > 0) out.push(fold(run));
        run = [];
    };
    for (const row of rows) {
        const prev = run[0];
        if (prev && (prev.name !== row.name || (byGroup && prev.group !== row.group))) flush();
        run.push(row);
    }
    flush();
    return out;
}

function fold(copies: TaskRow[]): TaskRow {
    if (copies.length === 1) return copies[0];
    const time = (d: Date | null | undefined) => (d ? new Date(d).getTime() : NaN);
    // NaN compares false, so a copy without the time never wins.
    const last = copies.reduce((a, b) => (time(b.lastRunAt) > time(a.lastRunAt) ? b : a));
    const scheduled = copies.filter((c) => c.nextRunAt);
    const next = scheduled.reduce(
        (a, b) => (time(b.nextRunAt) < time(a.nextRunAt) ? b : a),
        scheduled[0] ?? copies[0],
    );
    const online = copies.map((c) => c.runnerOnline);
    return {
        ...copies[0],
        lastRunAt: last.lastRunAt,
        lastRunId: last.lastRunId,
        lastRunStatus: last.lastRunStatus,
        nextRunAt: next.nextRunAt,
        scheduleSummary: next.scheduleSummary,
        scheduleTimezone: next.scheduleTimezone,
        enabled: copies.some((c) => c.enabled),
        source: copies.every((c) => c.source === "station") ? "station" : "toml",
        runnerOnline: online.includes(true) ? true : online.includes(undefined) ? undefined : false,
        copies,
    };
}
