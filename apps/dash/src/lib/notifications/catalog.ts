import type { NotifierDTO, NotifierType } from "#lib/api/notifications.js";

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
    // Makes a value for a secret the user would otherwise have to invent. The
    // field shows it, since the receiver needs a copy.
    generate?: () => string;
}

export interface ChannelSpec {
    type: NotifierType;
    label: string;
    fields: ChannelField[];
}

// A Standard Webhooks secret: "whsec_" and 32 random bytes in base64.
export function newSigningSecret(): string {
    return "whsec_" + btoa(String.fromCharCode(...crypto.getRandomValues(new Uint8Array(32))));
}

export const CHANNEL_SPECS: ChannelSpec[] = [
    {
        type: "inapp",
        label: "In-app inbox",
        fields: [],
    },
    {
        type: "webhook",
        label: "Webhook",
        fields: [
            {
                key: "url",
                label: "Endpoint URL",
                required: true,
                secret: true,
                placeholder: "https://example.com/hook",
            },
            {
                key: "signing_secret",
                label: "Signing secret",
                secret: true,
                placeholder: "whsec_…",
                generate: newSigningSecret,
            },
        ],
    },
    {
        type: "slack",
        label: "Slack",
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
            },
        ],
    },
    {
        type: "teams",
        label: "Microsoft Teams",
        fields: [
            {
                key: "webhook_url",
                label: "Workflow URL",
                required: true,
                secret: true,
                placeholder: "https://….logic.azure.com/workflows/…",
            },
        ],
    },
    {
        type: "discord",
        label: "Discord",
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
            },
            {
                key: "token",
                label: "Access token",
                secret: true,
                placeholder: "tk_…",
            },
        ],
    },
    {
        type: "gotify",
        label: "Gotify",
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
        type: "pagerduty",
        label: "PagerDuty",
        fields: [
            {
                key: "routing_key",
                label: "Integration key",
                required: true,
                secret: true,
                placeholder: "Events API v2 key",
            },
            {
                key: "region",
                label: "Service region",
                options: [
                    { value: "", label: "US" },
                    { value: "eu", label: "EU" },
                ],
            },
        ],
    },
    {
        type: "smtp",
        label: "Email (SMTP)",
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
                help: "Required with a host.",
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
    {
        value: "run.late",
        label: "Run late to start",
        phrase: "a run is late to start",
    },
    {
        value: "run.long_running",
        label: "Run taking too long",
        phrase: "a run takes too long",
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
    { value: "checkin.failed", label: "Check-in failed", phrase: "a check-in fails" },
    { value: "checkin.missed", label: "Check-in missed", phrase: "a check-in misses a ping" },
    {
        value: "checkin.recovered",
        label: "Check-in back on time",
        phrase: "a check-in is back on time",
    },
    {
        value: "checkin.machine_missed",
        label: "Machine stopped pinging",
        phrase: "a machine stops pinging its check-ins",
    },
    {
        value: "checkin.machine_recovered",
        label: "Machine pinging again",
        phrase: "a machine is pinging again",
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
    "run.late",
    "run.long_running",
    "run.recovered",
    "runner.offline",
    "runner.online",
    "runner.token_expiring",
    "service.fatal",
    "service.degraded",
    "service.recovered",
    "checkin.failed",
    "checkin.missed",
    "checkin.recovered",
    "checkin.machine_missed",
    "checkin.machine_recovered",
];

// The all-clears: one arriving marks its task's or runner's failures read.
export const RECOVERY_KINDS = [
    "run.recovered",
    "service.recovered",
    "runner.online",
    "checkin.recovered",
    "checkin.machine_recovered",
];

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

function kindLabel(kind: string): string {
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
