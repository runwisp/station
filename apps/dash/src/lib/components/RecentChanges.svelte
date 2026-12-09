<script lang="ts">
    import { apiClient } from "#lib/api/client.js";
    import { unwrap } from "#lib/api/errors.js";
    import {
        actionText,
        auditActor,
        auditLogHref,
        auditTargetLabel,
        type AuditEvent,
    } from "#lib/audit.js";
    import { changedFields, groupChanges } from "#lib/audit-groups.js";
    import { overrideLabel } from "@runwisp/station-ui/components/tasks/overrides.js";
    import { Card, Link, formatRelativeTime } from "@runwisp/ui";
    import { formatDateTime } from "@runwisp/ui/utils/format.js";

    // The latest audit events on some targets (who changed them: one task's
    // copies on several runners, or one runner), or by one user (what they
    // changed). The host checks canReadAudit first.
    let {
        orgId,
        targets,
        targetId,
        actor,
        title = "Recent changes",
    }: {
        orgId: string;
        /** The targets, e.g. a task's copies; runnerId names a copy's runner. */
        targets?: { id: string; runnerId?: string }[];
        /** One target, as targets={[{ id: targetId }]}. */
        targetId?: string;
        actor?: string;
        title?: string;
    } = $props();

    const all = $derived(targets ?? (targetId ? [{ id: targetId }] : []));
    // A string, so a new but equal targets array doesn't fetch again.
    const idKey = $derived(all.map((t) => t.id).join("\n"));
    const ids = $derived(idKey ? idKey.split("\n") : []);
    // Each row names its runners when there are several to tell apart.
    const several = $derived(all.length > 1);
    const rows = $derived(several ? 10 : 5);

    let events = $state<AuditEvent[] | null>(null);
    let failed = $state(false);

    $effect(() => {
        // One save on N copies is N events: fetch enough to fill the rows.
        const query = {
            limit: Math.min(200, rows * Math.max(1, ids.length)),
            targetId: ids.length ? ids : undefined,
            actor,
        };
        let stale = false;
        events = null;
        failed = false;
        apiClient
            .GET("/api/v1/orgs/{orgId}/audit-events", { params: { path: { orgId }, query } })
            .then(unwrap)
            .then((res) => {
                if (!stale) events = res.events ?? [];
            })
            .catch(() => {
                if (!stale) failed = true;
            });
        return () => (stale = true);
    });

    const groups = $derived(events ? groupChanges(events).slice(0, rows) : null);

    function text(e: AuditEvent): string {
        const fields = e.action === "task.update" ? changedFields(e) : [];
        return fields.length ? `Changed ${fields.map(overrideLabel).join(", ")}` : actionText(e);
    }

    function runners(targetIds: string[]): string {
        return targetIds.map((id) => all.find((t) => t.id === id)?.runnerId ?? id).join(", ");
    }
</script>

<Card padding="none">
    <div class="flex items-center justify-between gap-3 border-b border-outline-faint px-4 py-3">
        <h3 class="text-sm font-semibold text-on-surface">{title}</h3>
        <Link href={auditLogHref({ targetId: ids, actor })} class="text-xs">View all</Link>
    </div>
    {#if failed}
        <p class="px-4 py-3 text-sm text-on-surface-muted">Couldn't load the audit log.</p>
    {:else if groups === null}
        <p class="px-4 py-3 text-sm text-on-surface-muted">Loading…</p>
    {:else if groups.length === 0}
        <p class="px-4 py-3 text-sm text-on-surface-muted">Nothing recorded yet.</p>
    {:else}
        <ul class="divide-y divide-outline-faint">
            {#each groups as { event: e, targetIds } (e.id)}
                <li class="flex items-baseline justify-between gap-4 px-4 py-2.5 text-sm">
                    <span class="min-w-0 truncate text-on-surface" title={text(e)}>
                        {text(e)}
                        <span class="text-on-surface-muted">
                            · {actor ? auditTargetLabel(e) : auditActor(e)}
                            {#if several}· on {runners(targetIds)}{/if}
                        </span>
                    </span>
                    <span
                        class="shrink-0 text-xs whitespace-nowrap text-on-surface-muted"
                        title={formatDateTime(e.at)}
                    >
                        {formatRelativeTime(e.at)}
                    </span>
                </li>
            {/each}
        </ul>
    {/if}
</Card>
