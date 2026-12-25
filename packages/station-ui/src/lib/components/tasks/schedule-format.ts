import { humanizeCron } from "@runwisp/ui/components/dashboard/cron-format.js";
import { formatRelativeTime } from "@runwisp/ui/utils/format.js";

export function toTimestamp(value: number | Date | null | undefined): number | null {
    if (value instanceof Date) return Number.isNaN(value.getTime()) ? null : value.getTime();
    if (typeof value === "number") return Number.isNaN(value) ? null : value;
    return null;
}

function toDate(value: number | Date | null | undefined): Date | null {
    const ts = toTimestamp(value);
    return typeof ts === "number" ? new Date(ts) : null;
}

export function formatRelativeDate(value: number | Date | null | undefined): string {
    const date = toDate(value);
    return date ? formatRelativeTime(date) : "Calculating…";
}

/** With `timeZone`, renders the wall time in that zone plus a short zone label. */
export function formatAbsoluteDate(
    value: number | Date | null | undefined,
    timeZone?: string,
): string | undefined {
    const date = toDate(value);
    if (!date) return undefined;
    const opts: Intl.DateTimeFormatOptions = {
        month: "short",
        day: "numeric",
        hour: "2-digit",
        minute: "2-digit",
        hour12: false,
    };
    if (timeZone) {
        try {
            return date.toLocaleString(undefined, { ...opts, timeZone, timeZoneName: "short" });
        } catch {
            // Unknown zone (RangeError): fall back to the viewer's local time.
        }
    }
    return date.toLocaleString(undefined, opts);
}

/**
 * Whether a cron fires at fixed hours. The grammar is 5 fields, or 6 with a
 * leading seconds field, or a descriptor (@daily fires at midnight).
 */
export function pinsHour(cron: string): boolean {
    const expr = cron.trim();
    if (expr.startsWith("@"))
        return /^@(daily|midnight|weekly|monthly|yearly|annually)$/.test(expr);
    const fields = expr.split(/\s+/);
    return /\d/.test(fields[fields.length >= 6 ? 2 : 1] ?? "");
}

/**
 * " (UTC)"-style label for a cron's zone when it pins an hour, so "At 03:00"
 * isn't read as local time. Only when the zone differs from the viewer's,
 * unless `always`. An empty zone is evaluated as UTC by the scheduler.
 */
export function zoneSuffix(
    cron: string,
    timeZone: string | null | undefined,
    always = false,
): string {
    const zone = timeZone || "UTC";
    return !pinsHour(cron) || (!always && zone === Intl.DateTimeFormat().resolvedOptions().timeZone)
        ? ""
        : ` (${zone})`;
}

export function getExplanation(cron: string): string {
    if (!cron) return "Empty schedule";
    const { humanized, isHumanized } = humanizeCron(cron);
    return isHumanized ? humanized : "Invalid schedule";
}
