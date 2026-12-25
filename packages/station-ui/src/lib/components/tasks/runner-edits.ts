import {
    DEFINITION_KEYS,
    EDIT_FIELD_KEYS,
    RUNTIME_KEYS,
    SCHEDULING_KEYS,
    type TaskEditFields,
} from "./task-detail-state.js";
import { canonPatch, patchSince } from "./env-rows.js";
import type { SecretRef, TaskSchedule } from "./types.js";

// Unsaved edits to a task on several runners. Each runner keeps its own:
// an edit goes to the runners selected when it was made, and changing the
// selection later never moves, copies or drops it. Plain functions over plain
// objects, so they test without Svelte; RunnerDrafts holds them in $state.

/** A runner's task form: the editor's fields plus the schedules. */
export type FieldValues = TaskEditFields & { schedules: TaskSchedule[] };
export type FieldKey = keyof FieldValues;
/** Each runner's saved form, by runner id. */
export type Saved = Record<string, FieldValues>;
/** Each runner's unsaved values, by runner id; only the fields it changed. */
export type Edits = Record<string, Partial<FieldValues>>;

export const FIELD_KEYS: readonly FieldKey[] = [...EDIT_FIELD_KEYS, "schedules"];

/** The fields on each editor tab, for its unsaved dot. */
export const TAB_KEYS: Record<"definition" | "scheduling" | "runtime", readonly FieldKey[]> = {
    definition: DEFINITION_KEYS,
    scheduling: [...SCHEDULING_KEYS, "schedules"],
    runtime: RUNTIME_KEYS,
};

/**
 * A value as text that is equal for equal values. Schedules compare by what
 * a save sends: their ids and next fire times are each runner's own.
 */
function canon(key: FieldKey, value: unknown): string {
    if (key === "schedules")
        return JSON.stringify(
            ((value as TaskSchedule[] | undefined) ?? []).map((s) => [
                s.cron,
                s.timezone,
                s.enabled,
                s.input ?? "{}",
            ]),
        );
    if (key === "secretPatch") return canonPatch(value as FieldValues["secretPatch"]);
    // An empty env and none save the same.
    if (key === "env" && value && Object.keys(value).length === 0) return "null";
    return JSON.stringify(value ?? null);
}

export function valueOf(saved: Saved, edits: Edits, runner: string, key: FieldKey): unknown {
    const e = edits[runner];
    return e && key in e ? e[key] : saved[runner]?.[key];
}

/** Sets key to value on each runner; a runner back at its saved value has no edit. */
export function setValue(
    saved: Saved,
    edits: Edits,
    key: FieldKey,
    runners: readonly string[],
    value: unknown,
) {
    for (const id of runners) {
        if (!saved[id]) continue;
        const e = (edits[id] ??= {});
        if (canon(key, value) === canon(key, saved[id][key])) delete e[key];
        else (e as Record<string, unknown>)[key] = structuredClone(value);
        if (Object.keys(e).length === 0) delete edits[id];
    }
}

/**
 * The form on screen shows runner from; each field it changed there goes to
 * every runner in runners. The fields it didn't change stay as they are on
 * each runner, so a field that differs between them is left alone.
 */
export function applyForm(
    saved: Saved,
    edits: Edits,
    runners: readonly string[],
    from: string,
    form: FieldValues,
) {
    if (!saved[from]) return;
    for (const key of FIELD_KEYS) {
        if (canon(key, form[key]) !== canon(key, valueOf(saved, edits, from, key)))
            setValue(saved, edits, key, runners, form[key]);
    }
}

/** Drops the edits that were sent and saved; what changed since stays. */
export function settle(edits: Edits, sent: Edits) {
    for (const [id, s] of Object.entries(sent)) {
        const e = edits[id];
        if (!e) continue;
        for (const key of Object.keys(s) as FieldKey[]) {
            if (canon(key, e[key]) === canon(key, s[key])) delete e[key];
        }
        if (e.secretPatch) e.secretPatch = patchSince(s.secretPatch, e.secretPatch);
        if (Object.keys(e).length === 0) delete edits[id];
    }
}

/** Drops the edits a fresh load made equal to the saved values. */
export function prune(saved: Saved, edits: Edits) {
    for (const [id, e] of Object.entries(edits)) {
        if (!saved[id]) continue;
        for (const key of Object.keys(e) as FieldKey[]) {
            if (canon(key, e[key]) === canon(key, saved[id][key])) delete e[key];
        }
        if (Object.keys(e).length === 0) delete edits[id];
    }
}

/** The runners grouped by their values of keys, in the order given. */
export function groupsOf(
    saved: Saved,
    edits: Edits,
    keys: readonly FieldKey[],
    runners: readonly string[],
) {
    const out = new Map<string, { values: unknown[]; runners: string[]; edited: boolean }>();
    for (const id of runners) {
        if (!saved[id]) continue;
        const values = keys.map((k) => valueOf(saved, edits, id, k));
        const c = keys.map((k, i) => canon(k, values[i])).join("\u0000");
        const g = out.get(c) ?? { values, runners: [], edited: false };
        g.runners.push(id);
        g.edited ||= keys.some((k) => !!edits[id] && k in edits[id]);
        out.set(c, g);
    }
    return [...out.values()];
}

/** A field's new value and the runners it goes to. */
export interface PendingLine {
    key: FieldKey;
    value: unknown;
    runners: string[];
}

/** One line per field and new value. */
export function pendingOf(edits: Edits): PendingLine[] {
    const out = new Map<string, PendingLine>();
    for (const [id, e] of Object.entries(edits).sort(([a], [b]) => a.localeCompare(b))) {
        for (const key of Object.keys(e) as FieldKey[]) {
            const k = `${key}\u0000${canon(key, e[key])}`;
            const line = out.get(k) ?? { key, value: e[key], runners: [] };
            line.runners.push(id);
            out.set(k, line);
        }
    }
    return [...out.values()].sort((a, b) => FIELD_KEYS.indexOf(a.key) - FIELD_KEYS.indexOf(b.key));
}

/**
 * The secrets of several runners as one editor shows them: every name any
 * of them has, and how many of them have each station secret.
 */
export function secretCoverage(
    byRunner: Record<string, SecretRef[] | undefined>,
    runners: readonly string[],
) {
    const secrets = new Map<string, SecretRef>();
    const coverage: Record<string, { have: number; of: number }> = {};
    const known = runners.filter((id) => id in byRunner);
    for (const id of known) {
        for (const s of byRunner[id] ?? []) {
            if (s.source === "station") {
                secrets.set(s.name, s);
                (coverage[s.name] ??= { have: 0, of: known.length }).have++;
            } else if (!secrets.has(s.name)) secrets.set(s.name, s);
        }
    }
    return { secrets: [...secrets.values()], coverage };
}
