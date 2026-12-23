import type { Task, TaskParam } from "./types.js";

/** The task's parameters in declaration order (then by name), as the daemon sends them. */
export function taskParams(task: Pick<Task, "inputDefinition">): [string, TaskParam][] {
    return Object.entries(task.inputDefinition ?? {}).sort(
        ([a, pa], [b, pb]) => (pa.order ?? 0) - (pb.order ?? 0) || a.localeCompare(b),
    );
}

/**
 * The value each parameter runs with when none is passed: the task's own
 * input value, else the parameter's default. A flag is "true" or "false".
 */
export function paramDefaults(task: Pick<Task, "inputDefinition" | "defaultInput">) {
    const own = ownValues(task.defaultInput);
    const out: Record<string, string> = {};
    for (const [name, p] of taskParams(task)) {
        const v = typeof own[name] === "string" ? own[name] : (p.default ?? "");
        out[name] = p.kind === "flag" ? String(v === "true") : v;
    }
    return out;
}

/** A task's or schedule's input JSON as the values it holds. */
export function ownValues(json: string | undefined): Record<string, unknown> {
    try {
        return JSON.parse(json || "{}") ?? {};
    } catch {
        // An unreadable input falls back to the declared defaults.
        return {};
    }
}

/**
 * The values that differ from the defaults: all a run needs to pass. None
 * changed means the run takes the defaults, as Run now always did.
 */
export function changedValues(values: Record<string, string>, defaults: Record<string, string>) {
    return Object.fromEntries(Object.entries(values).filter(([k, v]) => v !== defaults[k]));
}

/** Why a value can't run, or "" when it can. */
export function paramError(p: TaskParam, value: string): string {
    if (p.kind === "flag") return "";
    // Emptying a default passes "", which no number or listed choice is.
    if (value === "" && (p.required || !p.default)) return p.required ? "Required" : "";
    if (p.choices?.length && !p.allowCustom && !p.choices.includes(value))
        return `Must be one of ${p.choices.join(", ")}`;
    // What the station's strconv.ParseFloat takes, no hex.
    if (p.type === "number" && !/^[+-]?(\d+\.?\d*|\.\d+)([eE][+-]?\d+)?$/.test(value))
        return "Must be a number";
    return "";
}
