import {
    fetchUnreadCount,
    listInbox,
    markAllNotificationsRead,
    markNotificationRead,
    type NotificationDTO,
} from "#lib/api/notifications.js";
import { RECOVERY_KINDS } from "#lib/notifications/catalog.js";
import { streamWhileShown } from "#lib/stream-while-shown.js";

const SSE_RETRY_BASE_MS = 1000;
const SSE_RETRY_MAX_MS = 30_000;
// The bell dropdown shows a short recent slice; the full inbox page paginates.
const RECENT_LIMIT = 20;

// The SSE `data:` frame: a backend msg.NotificationInboxEvent. Carries the
// org-wide unread total after the event so the badge updates without a refetch.
interface InboxFrame {
    orgId: string;
    id: string;
    fingerprint: string;
    kind: string;
    severity: string;
    taskName?: string;
    taskId?: string;
    runId?: string;
    runnerId?: string;
    title: string;
    body?: string;
    count: number;
    createdAt: number; // unix ms
    lastOccurredAt: number; // unix ms
    unreadCount: number;
}

// frameToNotification adapts a live SSE frame to the same shape the REST inbox
// returns, so the bell list renders one type. A freshly raised/coalesced row
// is unread (no readAt).
function frameToNotification(f: InboxFrame): NotificationDTO {
    return {
        id: f.id,
        fingerprint: f.fingerprint,
        kind: f.kind,
        severity: f.severity,
        taskName: f.taskName ?? "",
        taskId: f.taskId ?? "",
        runId: f.runId ?? "",
        runnerId: f.runnerId ?? "",
        title: f.title,
        body: f.body ?? "",
        count: f.count,
        createdAt: new Date(f.createdAt).toISOString(),
        lastOccurredAt: new Date(f.lastOccurredAt).toISOString(),
        occurrences: [],
    };
}

// SEVERITY_LABEL names a notification's severity for screen readers; the
// dot beside it only shows it as a colour.
export const SEVERITY_LABEL: Record<string, string> = {
    error: "Error",
    warn: "Warning",
    info: "Info",
};

// notificationHref is where a notification leads: the run it is about, the
// service's task, the runner, or the Channels tab for a failed delivery.
// Null when there is nowhere better than the inbox itself.
export function notificationHref(n: NotificationDTO): string | null {
    if (n.taskId && n.runId) return `/tasks/${n.taskId}/runs/${n.runId}`;
    if (n.kind === "notification.delivery_failed") return "/settings/notifications?tab=channels";
    if (n.kind.startsWith("runner.")) return n.runnerId ? `/runners/${n.runnerId}` : "/runners";
    if (n.kind.startsWith("checkin.machine_") && n.taskName)
        return `/check-ins?machine=${encodeURIComponent(n.taskName)}`;
    if (n.kind.startsWith("checkin."))
        return n.taskName ? `/check-ins/${encodeURIComponent(n.taskName)}` : "/check-ins";
    if (n.taskId) return `/tasks/${n.taskId}`;
    return null;
}

/**
 * InboxStore is a singleton-per-session reactive view of the in-app inbox: the
 * org-wide unread count and a short recent slice for the bell dropdown, kept
 * live by an SSE subscription. The full inbox page reuses listInbox directly
 * for pagination; this store is the always-on header surface.
 */
class InboxStore {
    unreadCount = $state(0);
    recent = $state<NotificationDTO[]>([]);
    connected = $state(false);

    #orgId: string | null = null;
    #es: EventSource | null = null;
    #retry = 0;
    #retryTimer: ReturnType<typeof setTimeout> | null = null;
    #unwatch: (() => void) | null = null;

    /** start (re)binds the store to an org: initial load + live stream. */
    start(orgId: string) {
        if (this.#orgId === orgId && this.#es) return;
        this.stop();
        this.#orgId = orgId;
        this.#open();
        this.#unwatch = streamWhileShown(
            () => this.#open(),
            () => this.#disconnect(),
            "close",
        );
    }

    stop() {
        this.#orgId = null;
        this.#unwatch?.();
        this.#unwatch = null;
        this.#disconnect();
    }

    #open() {
        this.#disconnect();
        void this.refresh();
        if (!document.hidden) this.#connect();
    }

    #disconnect() {
        if (this.#retryTimer) {
            clearTimeout(this.#retryTimer);
            this.#retryTimer = null;
        }
        if (this.#es) {
            this.#es.close();
            this.#es = null;
        }
        this.connected = false;
    }

    /** refresh reloads the unread count + recent slice over REST. */
    async refresh() {
        const orgId = this.#orgId;
        if (!orgId) return;
        try {
            const page = await listInbox(orgId);
            this.unreadCount = page.unreadCount;
            this.recent = page.notifications.slice(0, RECENT_LIMIT);
        } catch (err) {
            console.error("inbox: refresh failed", err);
        }
    }

    async markRead(id: string) {
        const orgId = this.#orgId;
        if (!orgId) return;
        // Optimistic: flip locally, then reconcile the count from the server.
        const item = this.recent.find((n) => n.id === id);
        if (item && !item.readAt) {
            item.readAt = new Date().toISOString();
            this.recent = [...this.recent];
            this.unreadCount = Math.max(0, this.unreadCount - 1);
        }
        try {
            await markNotificationRead(orgId, id);
            this.unreadCount = await fetchUnreadCount(orgId);
        } catch (err) {
            console.error("inbox: mark read failed", err);
        }
    }

    async markAllRead() {
        const orgId = this.#orgId;
        if (!orgId) return;
        const now = new Date().toISOString();
        this.recent = this.recent.map((n) => (n.readAt ? n : { ...n, readAt: now }));
        this.unreadCount = 0;
        try {
            await markAllNotificationsRead(orgId);
        } catch (err) {
            console.error("inbox: mark all read failed", err);
            void this.refresh();
        }
    }

    #connect() {
        const orgId = this.#orgId;
        if (!orgId) return;
        const url = `/api/v1/orgs/${encodeURIComponent(orgId)}/notifications/stream`;
        const es = new EventSource(url, { withCredentials: true });
        this.#es = es;

        es.onopen = () => {
            this.#retry = 0;
            this.connected = true;
        };

        es.onmessage = (ev) => {
            let frame: InboxFrame;
            try {
                frame = JSON.parse(ev.data) as InboxFrame;
            } catch (err) {
                console.error("inbox: invalid frame", err);
                return;
            }
            this.unreadCount = frame.unreadCount;
            const incoming = frameToNotification(frame);
            // Coalesced repeats reuse the same id: replace in place and float
            // to the top; otherwise prepend.
            const rest = this.recent.filter((n) => n.id !== incoming.id);
            this.recent = [incoming, ...rest].slice(0, RECENT_LIMIT);
            // An all-clear marked older entries read on the server.
            if (RECOVERY_KINDS.includes(frame.kind)) void this.refresh();
        };

        es.onerror = () => {
            es.close();
            this.#es = null;
            this.connected = false;
            if (!this.#orgId) return;
            const delay = Math.min(SSE_RETRY_BASE_MS * 2 ** this.#retry, SSE_RETRY_MAX_MS);
            this.#retry++;
            this.#retryTimer = setTimeout(() => {
                this.#retryTimer = null;
                if (this.#orgId) this.#connect();
            }, delay);
        };
    }
}

export const inbox = new InboxStore();
