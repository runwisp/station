import type { taskBody } from "#lib/task-edit.js";

// A save in the task page's All runners scope edits the task's copy on each
// runner. A copy can hold its own value in any field, so it sends only what
// the user changed (or chose to set on all).

export type TaskBody = ReturnType<typeof taskBody>;

/**
 * The keys of edited that differ from baseline, plus the forced ones.
 * clear lists only the fields newly emptied (or forced while empty).
 */
export function groupPatch(
    baseline: TaskBody,
    edited: TaskBody,
    forced: readonly string[],
): Partial<TaskBody> {
    const out: Record<string, unknown> = {};
    for (const [key, value] of Object.entries(edited)) {
        if (key === "clear" || value === undefined) continue;
        if (
            forced.includes(key) ||
            JSON.stringify(value) !== JSON.stringify(baseline[key as keyof TaskBody])
        )
            out[key] = value;
    }
    // The form omits an empty env (an omitted field is left as it is), so
    // setting "no variables" on every copy has to send it as {}.
    if (forced.includes("env") && edited.env === undefined) out.env = {};
    const clear = edited.clear.filter((k) => forced.includes(k) || !baseline.clear.includes(k));
    if (clear.length > 0) out.clear = clear;
    return out as Partial<TaskBody>;
}
