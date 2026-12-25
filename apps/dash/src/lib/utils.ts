import { isRecord } from "@runwisp/station-ui/utils/detail-state.js";

export function parseJsonRecord(json: string): Record<string, unknown> {
    try {
        const parsed: unknown = JSON.parse(json);
        return isRecord(parsed) ? parsed : {};
    } catch {
        return {};
    }
}

export function parseJsonStringRecord(json: string): Record<string, string> {
    const entries: [string, string][] = [];
    for (const [k, v] of Object.entries(parseJsonRecord(json))) {
        if (typeof v === "string") entries.push([k, v]);
    }
    return Object.fromEntries(entries);
}

export function parseDate(value: string | null | undefined): Date | null {
    if (!value) return null;
    const date = new Date(value);
    return Number.isNaN(date.getTime()) ? null : date;
}

/** The viewer's yyyy-mm-dd at time as an instant: the list shows local times, the API reads a bare date as UTC. */
export function localInstant(date: string | undefined, time: string): string | undefined {
    const d = new Date(`${date}T${time}`);
    return Number.isNaN(d.getTime()) ? undefined : d.toISOString();
}
