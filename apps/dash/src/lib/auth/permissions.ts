import { goto } from "$app/navigation";
import { can } from "@runwisp/station-common";
import type { RunBulkOp, ServiceControlAction } from "@runwisp/station-ui";

// Pattern matching and labels live in @runwisp/station-common; re-exported so
// call sites can use `$derived(can(perms, "members.read"))`.
export {
    can,
    canRunner,
    canSomeRunners,
    canSomeTasks,
    canTask,
    permissionLabel,
} from "@runwisp/station-common";

export function gotoForbidden(missingPermission?: string): void {
    goto(forbiddenHref(missingPermission), { replace: true });
}

// A load redirects here instead: goto can't run inside one.
export function forbiddenHref(missingPermission?: string): string {
    return missingPermission
        ? `/forbidden?perm=${encodeURIComponent(missingPermission)}`
        : "/forbidden";
}

// Whether granted may search logs: "logs.read", or a grant on some task's
// logs ("logs.[id].read"). The search covers the tasks the grants allow.
export function canSearchLogs(granted: readonly string[]): boolean {
    return (
        can(granted, "logs.read") || granted.some((g) => /^logs\.\[[^\]]+\]\.(read|\*)$/.test(g))
    );
}

const BULK_PERMS: Record<RunBulkOp, string> = {
    rerun: "tasks.run.start",
    cancel: "tasks.run.stop",
    delete: "tasks.run.delete",
    restore: "tasks.run.delete",
};

// The bulk run ops allowed permits, each by its own permission. allowed
// checks one "tasks.verb" permission where the ops apply (one task, or some).
export function allowedBulkOps(allowed: (perm: string) => boolean): RunBulkOp[] {
    return (Object.keys(BULK_PERMS) as RunBulkOp[]).filter((op) => allowed(BULK_PERMS[op]));
}

// The service actions allowed permits: tasks.run.start, .stop, .restart.
export function allowedServiceActions(allowed: (perm: string) => boolean): ServiceControlAction[] {
    return (["start", "stop", "restart"] as const).filter((a) => allowed(`tasks.run.${a}`));
}

// Connecting a runner creates it and mints its first token.
const CONNECT_RUNNER = ["runners.manage.create", "runners.manage.tokens"];

// The permission connecting a runner still needs, or null when granted has both.
export function missingToConnectRunner(granted: readonly string[]): string | null {
    return CONNECT_RUNNER.find((p) => !can(granted, p)) ?? null;
}
