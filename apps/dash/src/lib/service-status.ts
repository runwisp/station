import type { ServiceStatus } from "@runwisp/station-ui";
import { apiClient } from "#lib/api/client.js";
import { unwrap } from "#lib/api/errors.js";
import { toServiceStatus, type ServiceStatusFrame } from "#lib/api/mappers.js";
import { streamWhileShown } from "#lib/stream-while-shown.js";

/**
 * Watches a service's supervisor snapshot: one GET for the cold-start
 * snapshot, then live SSE patches (Hub publishes on every supervisor change).
 * No polling. onChange gets the snapshot (null when none is on hand: the
 * runner is offline or the service never reported) and whether one is.
 * Call stop() on teardown; refresh() re-reads the snapshot, e.g. after a
 * control action.
 */
export function watchServiceStatus(
    orgId: string,
    taskId: string,
    onChange: (status: ServiceStatus | null, available: boolean) => void,
): { refresh: () => void; stop: () => void } {
    let current: ServiceStatus | null = null;
    let stopped = false;

    // The snapshot GET after a control action races the live stream: with any
    // latency to the daemon it is answered before the daemon reacts, and its
    // late reply would put the pre-action state back on screen. reportedAt is
    // stamped station-side on every write, so the older snapshot loses.
    function apply(next: ServiceStatus | null, available: boolean) {
        if (stopped) return;
        if (next && current && next.reportedAt < current.reportedAt) return;
        current = next;
        onChange(next, available);
    }

    async function refresh() {
        try {
            const res = unwrap(
                await apiClient.GET("/api/v1/orgs/{orgId}/tasks/{taskId}/service/status", {
                    params: { path: { orgId, taskId } },
                }),
            );
            apply(res.available && res.status ? toServiceStatus(res.status) : null, res.available);
        } catch (err) {
            console.error("Failed to load service status", err);
        }
    }

    const url = `/api/v1/orgs/${encodeURIComponent(orgId)}/tasks/${encodeURIComponent(taskId)}/service/status/stream`;
    let es: EventSource | null = null;
    function open() {
        es?.close();
        void refresh();
        if (document.hidden) return;
        es = new EventSource(url, { withCredentials: true });
        es.onmessage = onFrame;
        // On error the browser auto-reconnects; a snapshot reload covers any gap
        // missed while disconnected.
        es.onerror = () => void refresh();
    }
    function onFrame(ev: MessageEvent) {
        try {
            const frame = JSON.parse(ev.data) as ServiceStatusFrame;
            // removed: no daemon has the service any more, as if never reported.
            if (frame.state === "removed") apply(null, false);
            else apply(toServiceStatus({ ...frame, state: frame.state }), true);
        } catch (err) {
            console.error("Failed to apply service status frame", err);
        }
    }
    open();
    const unwatch = streamWhileShown(open, () => es?.close(), "close");

    return {
        refresh: () => void refresh(),
        stop: () => {
            stopped = true;
            unwatch();
            es?.close();
        },
    };
}
