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
 * started (queued, for offline runners) and which couldn't.
 */
export async function startRuns(
    orgId: string,
    rows: RunTarget[],
    inputs?: Record<string, string>,
): Promise<void> {
    const results = await Promise.allSettled(
        rows.map((t) => dispatchTask(orgId, t.runnerId, t.id, inputs)),
    );
    let started = 0;
    let queued = false;
    const failures: string[] = [];
    rows.forEach((t, i) => {
        const r = results[i];
        if (r.status === "fulfilled") {
            started++;
            queued ||= t.runnerOnline === false;
        } else {
            failures.push(`${taskRef(t.runnerId, t.displayName)} (${errorMessage(r.reason)})`);
        }
    });
    if (started > 0) {
        toast.success(
            `Started ${started} run${started === 1 ? "" : "s"}` +
                (queued ? ". Runs for offline runners are queued until they reconnect." : ""),
        );
    }
    if (failures.length > 0) toast.warning(`Couldn't start ${failures.join(", ")}.`);
}
