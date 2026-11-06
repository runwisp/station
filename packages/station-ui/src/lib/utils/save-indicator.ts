import { formatRelativeTime } from "@runwisp/ui";

export function formatSavedSince(savedAt: number, now: number): string {
    const elapsedMilliseconds = now - savedAt;
    if (elapsedMilliseconds < 45000) return "just now";

    return formatRelativeTime(savedAt, new Date(now));
}
