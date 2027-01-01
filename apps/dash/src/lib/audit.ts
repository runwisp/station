import type { components } from "#lib/api/schema.js";
import { can } from "#lib/auth/permissions.js";

export type AuditEvent = components["schemas"]["AuditEventDTO"];

// Whether the audit log can be read: it is licensed, and the user may read it.
export function canReadAudit(
    user: { permissions: string[]; instance: { grants: string[] } } | null | undefined,
): boolean {
    return (
        !!user &&
        user.instance.grants.includes("audit_log") &&
        can(user.permissions, "org.manage.audit")
    );
}

interface AuditFilter {
    action?: string;
    // Several: events on any of them (one task's copies on several runners).
    targetId?: string | string[];
    actor?: string;
}

// The filter as a query string ("" without one), for the page and the export.
export function auditQuery(filter: AuditFilter): string {
    const sp = new URLSearchParams();
    for (const [k, v] of Object.entries(filter))
        for (const one of [v ?? []].flat()) if (one) sp.append(k, one);
    const q = sp.toString();
    return q ? `?${q}` : "";
}

// The audit log filtered to some targets or one actor.
export function auditLogHref(filter: AuditFilter): string {
    return `/settings/audit-log${auditQuery(filter)}`;
}

// Action codes in words; an action added later shows its code until it is listed.
const ACTION_TEXT: Record<string, string> = {
    "task.create": "Created a task",
    "task.update": "Changed a task",
    "task.rename": "Renamed a task",
    "task.delete": "Deleted a task",
    "task.delete_out_of_sync": "Removed out-of-sync tasks",
    "task.restore": "Restored an earlier version of a task",
    "task.clear_overrides": "Reset a task to its synced config",
    "service.start": "Started a service",
    "service.stop": "Stopped a service",
    "service.restart": "Restarted a service",
    "run.start": "Started a run",
    "run.stop": "Stopped a run",
    "run.bulk_stop": "Stopped runs",
    "run.bulk_rerun": "Reran runs",
    "run.bulk_delete": "Moved runs to the trash",
    "run.bulk_restore": "Restored runs from the trash",
    "check_in.create": "Created a check-in",
    "check_in.update": "Changed a check-in",
    "check_in.delete": "Deleted a check-in",
    "check_in.key_rotate": "Replaced the check-in key",
    "check_in.remove_machine": "Removed a machine from check-ins",
    "check_in.remove_machines": "Removed machines from a check-in",
    "runner.create": "Added a runner",
    "runner.update": "Changed a runner",
    "runner.delete": "Deleted a runner",
    "runner.restart": "Restarted a runner's daemons",
    "runner.upgrade": "Upgraded a runner's daemons",
    "runner.token_create": "Created a runner token",
    "runner.token_revoke": "Revoked a runner token",
    "member.invite": "Invited a member",
    "member.invite_link": "Copied an invite link",
    "member.join": "Joined",
    "member.update": "Changed a member's access",
    "member.remove": "Removed a member",
    "member.leave": "Left the organization",
    "member.decline": "Declined an invite",
    "role.create": "Created a role",
    "role.update": "Changed a role",
    "role.delete": "Deleted a role",
    "api_token.create": "Created an API token",
    "api_token.revoke": "Revoked an API token",
    "notifier.create": "Added a notification channel",
    "notifier.update": "Changed a notification channel",
    "notifier.delete": "Deleted a notification channel",
    "notifier.test": "Sent a test notification",
    "notification_route.create": "Added a routing rule",
    "notification_route.update": "Changed a routing rule",
    "notification_route.delete": "Deleted a routing rule",
    "notification.mute": "Turned notifications off",
    "notification.unmute": "Turned notifications back on",
    "org.update": "Changed the organization",
    "settings.update": "Changed settings",
};

export function actionText(e: AuditEvent): string {
    return ACTION_TEXT[e.action] ?? e.action;
}

export function auditActor(e: AuditEvent): string {
    if (e.actorKind === "system") return "System";
    const name = e.actorName || "deleted user";
    return e.actorKind === "api_token" ? `${name} (API token)` : name;
}

export function auditTargetLabel(e: AuditEvent): string {
    if (e.targetName) return e.targetName;
    if (e.targetKind === "run") return `Run #${e.targetId?.slice(-8).toUpperCase()}`;
    // Routing rules have no name.
    if (e.targetKind === "notification_route") return "Routing rule";
    return [e.targetKind?.replace("_", " "), e.targetId].filter(Boolean).join(" ");
}
