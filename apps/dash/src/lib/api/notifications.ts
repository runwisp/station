import { apiClient } from "#lib/api/client.js";
import { unwrap, unwrapVoid } from "#lib/api/errors.js";
import type { components } from "#lib/api/schema.js";

export type NotifierDTO = components["schemas"]["NotifierDTO"];
export type RouteDTO = components["schemas"]["RouteDTO"];
export type NotificationDTO = components["schemas"]["NotificationDTO"];
export type NotifierType = components["schemas"]["NotifierBody"]["type"];

// --- channel field schema -------------------------------------------------
// Single source of truth for the notifier editor. Mirrors the backend's
// notifymgmt/validate.go typeSpecs: which fields a channel takes, which are
// required, and which are secret (write-only, shown as "configured" on edit).

export interface ChannelField {
    key: string;
    label: string;
    help?: string;
    required?: boolean;
    secret?: boolean;
    placeholder?: string;
    // select options; when set the field renders as a dropdown.
    options?: { value: string; label: string }[];
}

export interface ChannelSpec {
    type: NotifierType;
    label: string;
    description: string;
    fields: ChannelField[];
}

export const CHANNEL_SPECS: ChannelSpec[] = [
    {
        type: "inapp",
        label: "In-app inbox",
        description: "Show notifications in the dashboard bell + inbox.",
        fields: [],
    },
    {
        type: "webhook",
        label: "Webhook",
        description: "POST a JSON payload to an HTTP endpoint.",
        fields: [
            {
                key: "url",
                label: "Endpoint URL",
                required: true,
                secret: true,
                placeholder: "https://example.com/hook",
                help: "The full URL to POST to. Stored encrypted.",
            },
        ],
    },
    {
        type: "slack",
        label: "Slack",
        description: "Post to a Slack incoming webhook.",
        fields: [
            {
                key: "webhook_url",
                label: "Incoming webhook URL",
                required: true,
                secret: true,
                placeholder: "https://hooks.slack.com/services/…",
            },
            {
                key: "channel",
                label: "Channel override",
                placeholder: "#alerts",
                help: "Optional. Overrides the webhook's default channel.",
            },
        ],
    },
    {
        type: "discord",
        label: "Discord",
        description: "Post to a Discord channel webhook.",
        fields: [
            {
                key: "webhook_url",
                label: "Webhook URL",
                required: true,
                secret: true,
                placeholder: "https://discord.com/api/webhooks/…",
            },
        ],
    },
    {
        type: "telegram",
        label: "Telegram",
        description: "Send a message via a Telegram bot.",
        fields: [
            {
                key: "bot_token",
                label: "Bot token",
                required: true,
                secret: true,
                placeholder: "123456:ABC-DEF…",
            },
            {
                key: "chat_id",
                label: "Chat ID",
                required: true,
                placeholder: "-1001234567890",
            },
            {
                key: "parse_mode",
                label: "Parse mode",
                options: [
                    { value: "", label: "Plain text" },
                    { value: "Markdown", label: "Markdown" },
                    { value: "MarkdownV2", label: "MarkdownV2" },
                    { value: "HTML", label: "HTML" },
                ],
            },
        ],
    },
    {
        type: "ntfy",
        label: "ntfy",
        description: "Publish to an ntfy topic (ntfy.sh or self-hosted).",
        fields: [
            {
                key: "topic",
                label: "Topic",
                required: true,
                placeholder: "runwisp-alerts",
                help: "Letters, digits, - and _. On ntfy.sh anyone who knows the topic can read it.",
            },
            {
                key: "url",
                label: "Server URL",
                placeholder: "https://ntfy.sh",
                help: "Optional. Defaults to https://ntfy.sh.",
            },
            {
                key: "token",
                label: "Access token",
                secret: true,
                placeholder: "tk_…",
                help: "Optional. For servers that require auth.",
            },
        ],
    },
    {
        type: "gotify",
        label: "Gotify",
        description: "Push to a Gotify server.",
        fields: [
            {
                key: "url",
                label: "Server URL",
                required: true,
                placeholder: "https://gotify.example.com",
            },
            {
                key: "token",
                label: "Application token",
                required: true,
                secret: true,
                placeholder: "A1b2C3…",
            },
        ],
    },
    {
        type: "pushover",
        label: "Pushover",
        description: "Push to the Pushover apps.",
        fields: [
            {
                key: "token",
                label: "Application token",
                required: true,
                secret: true,
                placeholder: "azGDORePK8gMaC0QOYAMyEEuzJnyUi",
            },
            {
                key: "user",
                label: "User or group key",
                required: true,
                placeholder: "uQiRzpo4DXghDmr9QzzfQu27cmVRsG",
            },
        ],
    },
    {
        type: "smtp",
        label: "Email (SMTP)",
        description: "Send email through an SMTP relay.",
        fields: [
            {
                key: "host",
                label: "SMTP host",
                placeholder: "smtp.example.com",
                help: "Leave empty to send through the station's own SMTP server.",
            },
            { key: "port", label: "Port", placeholder: "587" },
            {
                key: "from",
                label: "From address",
                placeholder: "alerts@example.com",
                help: "Required with a host. Without one, email goes out from the station's own sender.",
            },
            {
                key: "recipients",
                label: "Recipients",
                required: true,
                placeholder: "ops@example.com, oncall@example.com",
                help: "Comma- or space-separated list. Through the station's own server, only members' verified addresses (and domains the operator allows) are reached.",
            },
            { key: "username", label: "Username", placeholder: "Optional SMTP auth user" },
            {
                key: "password",
                label: "Password",
                secret: true,
                placeholder: "Optional SMTP auth password",
            },
            {
                key: "tls",
                label: "TLS mode",
                options: [
                    { value: "", label: "Auto (STARTTLS, or implicit on :465)" },
                    { value: "starttls", label: "STARTTLS" },
                    { value: "implicit", label: "Implicit TLS" },
                    { value: "none", label: "None (insecure)" },
                ],
            },
        ],
    },
    {
        type: "sendmail",
        label: "Email (sendmail)",
        description: "Send email through the Station host's MTA, like cron's MAILTO.",
        fields: [
            {
                key: "recipients",
                label: "Recipients",
                required: true,
                placeholder: "ops@example.com, oncall@example.com",
                help: "Comma- or space-separated list. Only members' verified addresses (and domains the operator allows) are reached.",
            },
        ],
    },
];

export function channelSpec(type: string): ChannelSpec | undefined {
    return CHANNEL_SPECS.find((s) => s.type === type);
}

export function channelLabel(type: string): string {
    return channelSpec(type)?.label ?? type;
}

// --- event kinds + severities (route predicates) --------------------------

// phrase completes "When …" in a routing rule's summary.
export const NOTIFICATION_KINDS: { value: string; label: string; phrase: string }[] = [
    { value: "run.succeeded", label: "Run succeeded", phrase: "a run succeeds" },
    { value: "run.failed", label: "Run failed", phrase: "a run fails" },
    { value: "run.timeout", label: "Run timed out", phrase: "a run times out" },
    { value: "run.crashed", label: "Run crashed", phrase: "a run crashes" },
    {
        value: "run.recovered",
        label: "Run recovered (succeeded after a failure)",
        phrase: "a run recovers",
    },
    { value: "run.stopped", label: "Run stopped", phrase: "a run is stopped" },
    { value: "run.started", label: "Run started", phrase: "a run starts" },
    {
        value: "run.missed",
        label: "Run missed (runner never came online)",
        phrase: "a run is missed",
    },
    {
        value: "run.queue_full",
        label: "Run skipped (queue full)",
        phrase: "a run is skipped (queue full)",
    },
    { value: "service.fatal", label: "Service failed (fatal)", phrase: "a service fails" },
    { value: "service.degraded", label: "Service degraded", phrase: "a service degrades" },
    { value: "service.recovered", label: "Service recovered", phrase: "a service recovers" },
    { value: "runner.offline", label: "Runner offline", phrase: "a runner goes offline" },
    { value: "runner.online", label: "Runner back online", phrase: "a runner comes back online" },
    {
        value: "runner.token_expiring",
        label: "Runner token expiring",
        phrase: "a runner's token is about to expire",
    },
];

// Everything that went wrong, and the all-clears that follow it: the
// "Failures" choice, and what a new org's rule sends to its inbox
// (notifymgmt defaults.go, in the same order).
export const FAILURE_KINDS = [
    "run.failed",
    "run.timeout",
    "run.crashed",
    "run.missed",
    "run.queue_full",
    "run.recovered",
    "runner.offline",
    "runner.online",
    "runner.token_expiring",
    "service.fatal",
    "service.degraded",
    "service.recovered",
];

// The all-clears: one arriving marks its task's or runner's failures read.
export const RECOVERY_KINDS = ["run.recovered", "service.recovered", "runner.online"];

/** Whether kinds is exactly the Failures set, in any order. */
export function isFailureKinds(kinds: string[]): boolean {
    return kinds.length === FAILURE_KINDS.length && FAILURE_KINDS.every((k) => kinds.includes(k));
}

/** A channel's name, with its type when the name doesn't already say it. */
export function channelName(n: NotifierDTO): string {
    const type = channelLabel(n.type);
    return n.displayName === type ? type : `${n.displayName} (${type})`;
}

// System kinds are raised by the backend (never user-routable, so kept out of
// NOTIFICATION_KINDS) but still surface in the inbox and want a friendly label.
const SYSTEM_KIND_LABELS: Record<string, string> = {
    "notification.delivery_failed": "Delivery failed",
};

export function kindLabel(kind: string): string {
    return (
        NOTIFICATION_KINDS.find((k) => k.value === kind)?.label ?? SYSTEM_KIND_LABELS[kind] ?? kind
    );
}

export function kindPhrase(kind: string): string {
    return (
        NOTIFICATION_KINDS.find((k) => k.value === kind)?.phrase ?? kindLabel(kind).toLowerCase()
    );
}

export const SEVERITIES: { value: "" | "info" | "warn" | "error"; label: string }[] = [
    { value: "", label: "Any severity" },
    { value: "info", label: "Info and above" },
    { value: "warn", label: "Warning and above" },
    { value: "error", label: "Error only" },
];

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
