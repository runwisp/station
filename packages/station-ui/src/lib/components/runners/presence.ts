import type { RunnerLiveConnection } from "./types.js";
import { formatRelativeCompact } from "@runwisp/ui";
import { DAY_MS } from "@runwisp/station-common";

// A heartbeat within ~45s (1.5x the 30s keepalive) reads as "live"; staler than
// that the socket is treated as gone. Shared by the header status, the host
// connectivity panel, and the daemon list so presence reads identically
// everywhere.
export const FRESH_MS = 45_000;

export function isLive(lastHeartbeat: Date | string | null | undefined): boolean {
    if (lastHeartbeat == null) return false;
    return Date.now() - new Date(lastHeartbeat).getTime() <= FRESH_MS;
}

export interface Presence {
    online: boolean;
    label: string;
}

// presenceFor labels a single connection given the map of live heartbeats keyed
// by connectionId (built from GET .../connections/live). No live entry means the
// socket is gone; a stale entry shows how long ago it last checked in.
export function presenceFor(
    connectionId: string,
    liveByConnId: Map<string, Date | string>,
    now: Date = new Date(),
): Presence {
    const hb = liveByConnId.get(connectionId);
    if (hb === undefined) return { online: false, label: "Offline" };
    if (isLive(hb)) return { online: true, label: "Connected" };
    return { online: false, label: `Last seen ${formatRelativeCompact(hb, now)} ago` };
}

export function liveHeartbeatMap(live: RunnerLiveConnection[]): Map<string, Date | string> {
    return new Map(live.map((c) => [c.connectionId, c.lastHeartbeat]));
}

// onlineDaemonCount counts how many live registry connections have a fresh
// heartbeat: the numerator in the cluster's "N of M online" and the signal
// that a host is currently connected.
export function onlineDaemonCount(live: RunnerLiveConnection[]): number {
    return live.filter((c) => isLive(c.lastHeartbeat)).length;
}

export type RunnerTone = "success" | "danger" | "muted";

export interface RunnerStatus {
    /** A StatusDot tone; RUNNER_TONE_TEXT is the matching label ink. */
    tone: RunnerTone;
    label: string;
}

// runnerStatus is the one wording and colour for a runner's state, shared by
// the runners list, the runner page and the Overview. Never connected is a
// setup step, not an outage: neutral, not red.
export function runnerStatus(
    enabled: boolean,
    online: boolean,
    lastSeenAt: Date | string | null | undefined,
): RunnerStatus {
    if (!enabled) return { tone: "muted", label: "Disabled" };
    if (online) return { tone: "success", label: "Online" };
    return lastSeenAt
        ? { tone: "danger", label: "Offline" }
        : { tone: "muted", label: "Not connected yet" };
}

// formatAgentVersion prints a daemon version: a "v1.2.3" string without its
// v, or the packed integer form (1002003 is 1.2.3).
export function formatAgentVersion(v: number | string | null | undefined): string {
    if (v == null) return "unknown";
    if (typeof v === "string") return v.replace(/^v/, "");
    const major = Math.floor(v / 1_000_000);
    const minor = Math.floor((v % 1_000_000) / 1_000);
    const patch = v % 1_000;
    return `${major}.${minor}.${patch}`;
}

// Lifetimes offered for a new runner token, in days. The API caps it at two years.
export const TOKEN_EXPIRY_DAYS: Record<string, number> = {
    "30d": 30,
    "90d": 90,
    "1y": 365,
    "2y": 730,
};

// tokenExpiryDays is the days left on a runner's token once it is inside the
// two weeks the station warns in (runner.token_expiring), else null.
export function tokenExpiryDays(
    tokenExpiresAt: Date | string | null | undefined,
    now: number,
): number | null {
    if (!tokenExpiresAt) return null;
    const left = new Date(tokenExpiresAt).getTime() - now;
    return left <= 14 * DAY_MS ? Math.max(0, Math.ceil(left / DAY_MS)) : null;
}

// tokenExpiryLabel words tokenExpiryDays for a badge or banner.
export function tokenExpiryLabel(days: number): string {
    if (days === 0) return "Token expires today";
    return `Token expires in ${days} ${days === 1 ? "day" : "days"}`;
}

export const RUNNER_TONE_TEXT: Record<RunnerTone, string> = {
    success: "text-success-soft-text",
    danger: "text-danger-soft-text",
    muted: "text-on-surface-muted",
};
