import { apiClient } from "#lib/api/client.js";
import { unwrap, unwrapVoid } from "#lib/api/errors.js";
import type { components } from "#lib/api/schema.js";

export type NotifierDTO = components["schemas"]["NotifierDTO"];
export type RouteDTO = components["schemas"]["RouteDTO"];
export type NotificationDTO = components["schemas"]["NotificationDTO"];
export type NotifierType = components["schemas"]["NotifierBody"]["type"];

// --- API wrappers ----------------------------------------------------------

export interface NotifierInput {
    type: NotifierType;
    displayName: string;
    enabled: boolean;
    config: Record<string, string>;
    secrets: Record<string, string>;
}

/** Which page of a cursor-paged list to read. */
export interface PageQuery {
    limit?: number;
    after?: string;
}

/** One page of the org's channels, in id order. */
export async function listNotifiers(orgId: string, query: PageQuery = {}) {
    return unwrap(
        await apiClient.GET("/api/v1/orgs/{orgId}/notifiers", {
            params: { path: { orgId }, query },
        }),
    );
}

export async function createNotifier(orgId: string, input: NotifierInput): Promise<NotifierDTO> {
    return unwrap(
        await apiClient.POST("/api/v1/orgs/{orgId}/notifiers", {
            params: { path: { orgId } },
            body: input,
        }),
    ).notifier;
}

export async function updateNotifier(
    orgId: string,
    notifierId: string,
    input: NotifierInput,
): Promise<void> {
    unwrap(
        await apiClient.PATCH("/api/v1/orgs/{orgId}/notifiers/{notifierId}", {
            params: { path: { orgId, notifierId } },
            body: input,
        }),
    );
}

export async function deleteNotifier(orgId: string, notifierId: string): Promise<void> {
    unwrapVoid(
        await apiClient.DELETE("/api/v1/orgs/{orgId}/notifiers/{notifierId}", {
            params: { path: { orgId, notifierId } },
        }),
    );
}

// testNotifier sends a test message through a channel now; throws with the
// channel's own error when delivery fails.
export async function testNotifier(orgId: string, notifierId: string): Promise<void> {
    unwrapVoid(
        await apiClient.POST("/api/v1/orgs/{orgId}/notifiers/{notifierId}/test", {
            params: { path: { orgId, notifierId } },
        }),
    );
}

export interface RouteInput {
    enabled: boolean;
    kinds: string[];
    minSeverity: "" | "info" | "warn" | "error";
    taskGlob: string;
    runnerIds: string[];
    notifierIds: string[];
}

/** A rule's fields as the API takes them back, for saving it with one change. */
export function routeInput(r: RouteDTO): RouteInput {
    return {
        enabled: r.enabled,
        kinds: r.kinds ?? [],
        minSeverity: (r.minSeverity ?? "") as RouteInput["minSeverity"],
        taskGlob: r.taskGlob ?? "",
        runnerIds: r.runnerIds ?? [],
        notifierIds: r.notifierIds ?? [],
    };
}

/** One page of the org's routing rules, in id (creation) order. */
export async function listRoutes(orgId: string, query: PageQuery = {}) {
    return unwrap(
        await apiClient.GET("/api/v1/orgs/{orgId}/notification-routes", {
            params: { path: { orgId }, query },
        }),
    );
}

export async function createRoute(orgId: string, input: RouteInput): Promise<void> {
    unwrap(
        await apiClient.POST("/api/v1/orgs/{orgId}/notification-routes", {
            params: { path: { orgId } },
            body: input,
        }),
    );
}

export async function updateRoute(
    orgId: string,
    routeId: string,
    input: RouteInput,
): Promise<void> {
    unwrap(
        await apiClient.PATCH("/api/v1/orgs/{orgId}/notification-routes/{routeId}", {
            params: { path: { orgId, routeId } },
            body: input,
        }),
    );
}

export async function deleteRoute(orgId: string, routeId: string): Promise<void> {
    unwrapVoid(
        await apiClient.DELETE("/api/v1/orgs/{orgId}/notification-routes/{routeId}", {
            params: { path: { orgId, routeId } },
        }),
    );
}

export interface InboxPage {
    notifications: NotificationDTO[];
    unreadCount: number;
    nextCursor: string;
}

/** Some tasks' (one task's copies on several runners) or one runner's
 * notifications (a runner's include its tasks'). */
export interface InboxFilter {
    taskId?: string[];
    runnerId?: string;
}

export async function listInbox(
    orgId: string,
    after?: string,
    filter: InboxFilter = {},
): Promise<InboxPage> {
    const res = unwrap(
        await apiClient.GET("/api/v1/orgs/{orgId}/notifications", {
            params: { path: { orgId }, query: { ...filter, ...(after ? { after } : {}) } },
        }),
    );
    return {
        notifications: res.notifications ?? [],
        unreadCount: res.unreadCount,
        nextCursor: res.nextCursor,
    };
}

export async function fetchUnreadCount(orgId: string): Promise<number> {
    const res = unwrap(
        await apiClient.GET("/api/v1/orgs/{orgId}/notifications/unread-count", {
            params: { path: { orgId } },
        }),
    );
    return res.unreadCount;
}

export async function markNotificationRead(orgId: string, notificationId: string): Promise<void> {
    unwrapVoid(
        await apiClient.POST("/api/v1/orgs/{orgId}/notifications/{notificationId}/read", {
            params: { path: { orgId, notificationId } },
        }),
    );
}

export async function markNotificationUnread(orgId: string, notificationId: string): Promise<void> {
    unwrapVoid(
        await apiClient.POST("/api/v1/orgs/{orgId}/notifications/{notificationId}/unread", {
            params: { path: { orgId, notificationId } },
        }),
    );
}

export async function markAllNotificationsRead(orgId: string): Promise<void> {
    unwrapVoid(
        await apiClient.POST("/api/v1/orgs/{orgId}/notifications/read-all", {
            params: { path: { orgId } },
        }),
    );
}

export type MuteKind = "task" | "runner";

/** The tasks and runners whose notifications are off, as muteKey(kind, id). */
export async function listMuted(orgId: string): Promise<Set<string>> {
    const res = unwrap(
        await apiClient.GET("/api/v1/orgs/{orgId}/notification-mutes", {
            params: { path: { orgId } },
        }),
    );
    return new Set((res.mutes ?? []).map((m) => muteKey(m.kind as MuteKind, m.targetId)));
}

export const muteKey = (kind: MuteKind, id: string) => `${kind}:${id}`;

/** Turns a task's or runner's notifications off (muted) or back on. */
export async function setMuted(
    orgId: string,
    kind: MuteKind,
    id: string,
    muted: boolean,
): Promise<void> {
    const params = { params: { path: { orgId, kind, targetId: id } } };
    const path = "/api/v1/orgs/{orgId}/notification-mutes/{kind}/{targetId}";
    unwrapVoid(muted ? await apiClient.PUT(path, params) : await apiClient.DELETE(path, params));
}
