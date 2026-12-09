import { nameList, runNumber } from "@runwisp/station-common";

/** One run's outcome in a bulk run operation, as the station answers it. */
export interface BulkItem {
    runId: string;
    outcome: string;
    reason?: string;
}

/**
 * Which runs a bulk operation left alone, and why, grouped by reason:
 * "backup #12 and backup #13: still running. nightly #9: its runner is
 * disabled." runs names them (the rows on screen); a run not among them goes
 * by its id.
 */
export function bulkSkips(
    results: BulkItem[],
    runs: { id: string; taskCounter?: number | null; taskDisplayName?: string }[],
): string {
    const byReason = new Map<string, string[]>();
    for (const r of results) {
        if (r.outcome === "ok") continue;
        const run = runs.find((x) => x.id === r.runId);
        const num = runNumber(run ?? { id: r.runId });
        const name = run?.taskDisplayName ? `${run.taskDisplayName} ${num}` : num;
        const reason = r.reason || r.outcome.replace("_", " ");
        byReason.set(reason, [...(byReason.get(reason) ?? []), name]);
    }
    return [...byReason].map(([reason, names]) => `${nameList(names)}: ${reason}.`).join(" ");
}
