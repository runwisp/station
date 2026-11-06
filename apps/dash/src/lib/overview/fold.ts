// Folds a newest-first run list for the activity feed: a task's successes
// fold into one entry, placed where its newest one sits, so a task firing
// every minute can't push everything else off the list. Other tasks' runs in
// between don't break the streak; the task's own failure, running or queued
// run does, and always keeps its own row. So a fold is always back-to-back
// runs of one task that all succeeded.

type Foldable = { taskId: string; status: string };

export type Fold<T> = {
    /** The newest run of the fold; the row links to it. */
    head: T;
    /** The older runs folded under it, newest first. */
    rest: T[];
};

export function foldRuns<T extends Foldable>(runs: T[]): Fold<T>[] {
    const out: Fold<T>[] = [];
    // Each task's success streak still open for older runs to join.
    const open = new Map<string, Fold<T>>();
    for (const run of runs) {
        const streak = open.get(run.taskId);
        if (run.status !== "success") {
            open.delete(run.taskId);
            out.push({ head: run, rest: [] });
        } else if (streak) {
            streak.rest.push(run);
        } else {
            const fold: Fold<T> = { head: run, rest: [] };
            open.set(run.taskId, fold);
            out.push(fold);
        }
    }
    return out;
}
