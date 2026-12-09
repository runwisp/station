import type { taskBody } from "#lib/task-edit.js";

// A save on a task on several runners edits the task's copy on each. A copy
// can hold its own value in any field, so it sends only what changed there.

export type TaskBody = ReturnType<typeof taskBody>;

/** The keys of edited that differ from baseline; clear lists the newly emptied ones. */
export function groupPatch(baseline: TaskBody, edited: TaskBody): Partial<TaskBody> {
    const out: Record<string, unknown> = {};
    for (const [key, value] of Object.entries(edited)) {
        if (key === "clear" || value === undefined) continue;
        if (JSON.stringify(value) !== JSON.stringify(baseline[key as keyof TaskBody]))
            out[key] = value;
    }
    const clear = edited.clear.filter((k) => !baseline.clear.includes(k));
    if (clear.length > 0) out.clear = clear;
    return out as Partial<TaskBody>;
}

/** Runners whose patches are equal, so one request saves them all. */
export function samePatches<T>(patches: { runnerId: string; patch: T }[]) {
    const out = new Map<string, { runnerIds: string[]; patch: T }>();
    for (const { runnerId, patch } of patches) {
        const k = JSON.stringify(patch);
        const g = out.get(k) ?? { runnerIds: [], patch };
        g.runnerIds.push(runnerId);
        out.set(k, g);
    }
    return [...out.values()];
}
