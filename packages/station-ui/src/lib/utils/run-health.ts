import { formatDuration, formatRelativeTime } from "@runwisp/ui/utils/format.js";

/** How a task's or runner's runs went over the last 7 days. */
export interface RunHealth {
    lastSuccessAt: Date | null;
    /** succeeded / (succeeded + failed); null when no run finished either way. */
    successRate: number | null;
    medianSuccessMs: number | null;
}

/**
 * "Last success 3 hours ago · 96% over 7 days · usually 1m 40s", leaving out
 * each part without data; "" when there is none. Given the last run's start,
 * "Last success" goes when that run is the success: the page already says when.
 */
export function runHealthLine(
    h: RunHealth | null | undefined,
    now: Date,
    lastRunAt?: Date | null,
): string {
    if (!h) return "";
    const lastWasSuccess = !!h.lastSuccessAt && !!lastRunAt && h.lastSuccessAt >= lastRunAt;
    return [
        h.lastSuccessAt &&
            !lastWasSuccess &&
            `Last success ${formatRelativeTime(h.lastSuccessAt, now)}`,
        // Floored, so 100% means no failure at all.
        h.successRate != null && `${Math.floor(h.successRate * 100)}% over 7 days`,
        h.medianSuccessMs != null && `usually ${formatDuration(h.medianSuccessMs)}`,
    ]
        .filter(Boolean)
        .join(" · ");
}
