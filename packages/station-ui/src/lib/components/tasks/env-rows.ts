import type { KeyValue } from "./script-editor/KeyValueCollection.svelte";

/** An env map as editor rows. */
export const toEnvRows = (m: Record<string, string> | null | undefined): KeyValue[] =>
    Object.entries(m ?? {}).map(([key, value]) => ({ key, value: String(value) }));

/** Editor rows as an env map; blank keys are dropped, a later row wins. */
export function fromEnvRows(rows: KeyValue[]): Record<string, string> {
    const out: Record<string, string> = {};
    for (const row of rows) {
        const key = row.key.trim();
        if (key) out[key] = row.value;
    }
    return out;
}
