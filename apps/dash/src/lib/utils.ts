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
