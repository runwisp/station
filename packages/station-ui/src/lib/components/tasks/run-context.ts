// runContext places a run among its task's recent runs: its neighbours for
// prev/next, how long a run usually takes, and whether a failure is new,
// part of a streak, or already fixed by a later run. Every answer is
// optional: with too little history it says nothing rather than guess.

import { isTerminalExecStatus, runNumber } from "@runwisp/station-common";
import { getStatusDisplay } from "./status-display.js";
import type { TaskRun } from "./types.js";

interface RunContext {
    prev: TaskRun | null;
    next: TaskRun | null;
    /** Median duration of the task's recent successful runs, in ms. */
    usualMs: number | null;
    /** "3rd failure in a row", "first failure after 12 successes", "back to normal after 2 failures". */
    streak: string | null;
    /** The task's newest run, when it succeeded after this failure ("#45 succeeded"). */
    newer: { run: TaskRun; label: string } | null;
}

/** Fewest successful runs a "usual" duration is taken from. */
const USUAL_MIN_SAMPLES = 3;

const EMPTY: RunContext = { prev: null, next: null, usualMs: null, streak: null, newer: null };

// A lost-contact run may still be running: its end is a guess, not a failure.
export function failed(r: Pick<TaskRun, "status" | "endReason" | "isFailure">): boolean {
    return (
        getStatusDisplay(r.status).statusVariant === "failed" &&
        r.isFailure !== false &&
        r.endReason !== "connection-lost"
    );
}

/** Runs that say nothing about health: skipped, stopped, still going. */
function counts(r: TaskRun): boolean {
    return r.status === "ok" || failed(r);
}

function ordinal(n: number): string {
    const tens = n % 100;
    const suffix = tens >= 11 && tens <= 13 ? "th" : (["th", "st", "nd", "rd"][n % 10] ?? "th");
    return `${n}${suffix}`;
}

function median(values: number[]): number {
    const sorted = [...values].sort((a, b) => a - b);
    const mid = sorted.length >> 1;
    return sorted.length % 2 ? sorted[mid] : (sorted[mid - 1] + sorted[mid]) / 2;
}

/**
 * recent is the task's latest runs in any order, ideally including this one.
 * complete says recent reaches back to the task's first run, so a streak
 * that runs off its end is exact rather than "N+".
 */
export function runContext(
    run: TaskRun,
    recent: readonly TaskRun[],
    complete = false,
    service = false,
): RunContext {
    const me = run.taskCounter;
    if (!me) return EMPTY;
    const others = recent.filter((r) => r.id !== run.id && r.taskCounter);
    const older = others
        .filter((r) => r.taskCounter! < me)
        .sort((a, b) => b.taskCounter! - a.taskCounter!);
    const newer = others
        .filter((r) => r.taskCounter! > me)
        .sort((a, b) => a.taskCounter! - b.taskCounter!);
    const ctx: RunContext = { ...EMPTY, prev: older[0] ?? null, next: newer[0] ?? null };
    // A service's instance runs end when someone restarts it; their
    // durations and streaks mean nothing.
    if (service) return ctx;

    const durations = others
        .filter((r) => r.status === "ok" && r.duration > 0)
        .map((r) => r.duration);
    if (durations.length >= USUAL_MIN_SAMPLES) ctx.usualMs = median(durations);

    if (!isTerminalExecStatus(run.status) || !counts(run)) return ctx;
    const history = older.filter(counts);
    const lead = history.findIndex((r) => failed(r) !== failed(run));
    const same = lead === -1 ? history.length : lead;
    const exact = lead !== -1 || complete;
    if (failed(run)) {
        const inRow = same + 1;
        if (inRow > 1)
            ctx.streak = exact
                ? `${ordinal(inRow)} failure in a row`
                : `${inRow}+ failures in a row`;
        else {
            const oks = history.slice(1).findIndex(failed);
            const okRun = oks === -1 ? history.length : oks + 1;
            if (lead === 0 && okRun >= 3)
                ctx.streak = `First failure after ${okRun}${oks === -1 && !complete ? "+" : ""} successes`;
        }
        // Only a later success changes what this failure means; a later
        // failure is already said by the streak.
        const latest = newer.at(-1);
        if (latest?.status === "ok")
            ctx.newer = { run: latest, label: `${runNumber(latest)} succeeded` };
    } else if (lead === 0) {
        const fails = history.findIndex((r) => !failed(r));
        const n = fails === -1 ? history.length : fails;
        ctx.streak = `Back to normal after ${n === 1 ? "a failure" : `${n}${fails === -1 && !complete ? "+" : ""} failures`}`;
    }
    return ctx;
}

/**
 * The duration hint: "usually 40s" while running, and on a finished run only
 * when it took clearly longer than usual (1.5x and 5s more, the same floor
 * the daemon UI uses for duration).
 */
export function slowerThanUsual(durationMs: number, usualMs: number | null): boolean {
    return usualMs != null && durationMs >= usualMs * 1.5 && durationMs - usualMs >= 5000;
}
