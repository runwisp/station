import { taskRef } from "@runwisp/station-common";
import { toast } from "@runwisp/ui/utils/toast.svelte.js";
import { dispatchTask } from "#lib/api/client.js";
import { errorMessage } from "#lib/api/errors.js";

/** What starting a task's run needs to know about it. */
export interface RunTarget {
    id: string;
    runnerId: string;
    displayName: string;
    runnerOnline?: boolean | null;
}

/**
 * Starts one run per task and reports the outcome in toasts: how many
 * started (queued, for offline runners) and which couldn't. Returns the
 * started runs' ids.
 */
export async function startRuns(
    orgId: string,
    rows: RunTarget[],
    inputs?: Record<string, string>,
): Promise<string[]> {
    const results = await Promise.allSettled(
        rows.map((t) => dispatchTask(orgId, t.runnerId, t.id, inputs)),
    );
    const ids: string[] = [];
    let queued = false;
    const failures: string[] = [];
    rows.forEach((t, i) => {
        const r = results[i];
        if (r.status === "fulfilled") {
            ids.push(r.value);
            queued ||= t.runnerOnline === false;
        } else {
            failures.push(`${taskRef(t.runnerId, t.displayName)} (${errorMessage(r.reason)})`);
        }
    });
    const started = ids.length;
    if (started > 0) {
        toast.success(
            `Started ${started} run${started === 1 ? "" : "s"}` +
                (queued ? ". Runs for offline runners are queued until they reconnect." : ""),
        );
    }
    if (failures.length > 0) toast.warning(`Couldn't start ${failures.join(", ")}.`);
    return ids;
}

/**
 * Refetches until every started run is listed: the scheduler inserts a run
 * just after its 202 (~100-300ms). Gives up after ~3s, as a filter may hide them.
 */
export async function untilListed(
    ids: string[],
    refetch: () => Promise<void>,
    listed: () => { id: string }[],
): Promise<void> {
    for (let i = 0; i < 12 && ids.some((id) => !listed().some((r) => r.id === id)); i++) {
        if (i > 0) await new Promise((r) => setTimeout(r, 250));
        await refetch();
    }
}
