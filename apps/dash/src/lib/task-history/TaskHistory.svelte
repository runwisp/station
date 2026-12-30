<script lang="ts">
    import { page } from "$app/state";
    import { untrack } from "svelte";
    import { apiClient } from "#lib/api/client.js";
    import { unwrap } from "#lib/api/errors.js";
    import { actionText, auditActor, auditLogHref, type AuditEvent } from "#lib/audit.js";
    import { changedFields, groupChanges } from "#lib/audit-groups.js";
    import { overrideLabel, runnerNames } from "@runwisp/station-ui/components/tasks/overrides.js";
    import { Card, Link, formatAge } from "@runwisp/ui";
    import { formatDateTime } from "@runwisp/ui/utils/format.js";
    import { fetchTaskChanges } from "./api.js";
    import { changeText, type TaskChange } from "./history.js";
    import TaskChangeModal from "./TaskChangeModal.svelte";

    // A task's Changes tab: its saved versions, each opening to compare and
    // restore. Who may read the audit log also gets what only that has: who made
    // each change, the task's creation, service controls, older changes.
    let {
        orgId,
        copies,
        audit,
        version,
        onRestored,
    }: {
        orgId: string;
        /** The task's copies shown, by runner. */
        copies: { id: string; runnerId: string }[];
        /** The viewer may read the audit log (canReadAudit). */
        audit: boolean;
        /** Loads the list again when it changes: the task as last loaded. */
        version: unknown;
        /** Takes the restored fields into the page; unset when the viewer can't edit. */
        onRestored?: (fields: string[]) => Promise<void>;
    } = $props();

    interface Row {
        id: string;
        at: string;
        text: string;
        /** Unset without the audit log: the history doesn't know who. */
        actor?: string;
        runnerIds: string[];
        change?: TaskChange;
    }

    const several = $derived(copies.length > 1);
    // A string, so a new but equal array doesn't fetch again.
    const key = $derived(JSON.stringify(copies.map((c) => [c.id, c.runnerId])));

    let rows = $state<Row[] | null>(null);
    let failed = $state(false);
    let opened = $state<Row | null>(null);

    async function load(): Promise<Row[]> {
        const ids = copies.map((c) => c.id);
        const [changes, events] = await Promise.all([
            fetchTaskChanges(
                orgId,
                ids[0],
                copies.map((c) => c.runnerId),
            ),
            audit ? fetchAudit(ids) : [],
        ]);
        // ponytail: the newest 200 events, so a task on many runners may miss
        // the name on its oldest changes; page through if that matters.
        const actors = new Map(events.map((e) => [e.details?.changeId, auditActor(e)]));
        return [
            ...changes.map((c) => ({
                id: c.id,
                at: c.at,
                text: changeText(c),
                actor: actors.get(c.id),
                runnerIds: c.runnerIds,
                change: c,
            })),
            // The history has an update's own row, with its versions.
            ...groupChanges(events.filter((e) => !e.details?.changeId)).map((g) => ({
                id: g.event.id,
                at: g.event.at,
                text: auditText(g.event),
                actor: auditActor(g.event),
                runnerIds: g.targetIds.map((id) => copies.find((c) => c.id === id)?.runnerId ?? id),
            })),
        ].sort((a, b) => Date.parse(b.at) - Date.parse(a.at));
    }

    async function fetchAudit(targetId: string[]): Promise<AuditEvent[]> {
        const res = unwrap(
            await apiClient.GET("/api/v1/orgs/{orgId}/audit-events", {
                params: { path: { orgId }, query: { targetId, limit: 200 } },
            }),
        );
        return res.events ?? [];
    }

    function auditText(e: AuditEvent): string {
        const fields = e.action === "task.update" ? changedFields(e) : [];
        return fields.length ? `Changed ${fields.map(overrideLabel).join(", ")}` : actionText(e);
    }

    // The audit log links to a change as ?change=; it opens once. Read before
    // the rows arrive, as the runs list drops it from the URL (writeTableQuery).
    let linked = page.url.searchParams.get("change");

    let shownKey = "";
    $effect(() => {
        void version;
        const k = key;
        let stale = false;
        failed = false;
        // Another task: don't show this one's rows meanwhile.
        if (k !== shownKey) rows = null;
        shownKey = k;
        untrack(load).then(
            (r) => {
                if (stale) return;
                rows = r;
                if (linked) opened = r.find((row) => row.change?.id === linked) ?? null;
                linked = null;
            },
            () => {
                if (!stale) failed = true;
            },
        );
        return () => (stale = true);
    });
</script>

{#snippet body(row: Row)}
    <span class="min-w-0 truncate text-on-surface" title={row.text}>
        {row.text}
        <span class="text-on-surface-muted">
            {#if row.actor}· {row.actor}{/if}
            {#if several}· on {runnerNames(row.runnerIds, copies.length)}{/if}
        </span>
    </span>
    <span
        class="shrink-0 text-xs whitespace-nowrap text-on-surface-muted"
        title={formatDateTime(row.at)}
    >
        {formatAge(row.at)}
    </span>
{/snippet}

<Card padding="none">
    {#if audit}
        <div
            class="flex items-center justify-between gap-3 border-b border-outline-faint px-4 py-3"
        >
            <h3 class="text-sm font-semibold text-on-surface">Changes</h3>
            <Link href={auditLogHref({ targetId: copies.map((c) => c.id) })} class="text-xs">
                Audit log
            </Link>
        </div>
    {/if}
    {#if failed}
        <p class="px-4 py-3 text-sm text-on-surface-muted">Couldn't load the changes.</p>
    {:else if rows === null}
        <p class="px-4 py-3 text-sm text-on-surface-muted">Loading…</p>
    {:else if rows.length === 0}
        <p class="px-4 py-3 text-sm text-on-surface-muted">No changes yet.</p>
    {:else}
        <ul class="divide-y divide-outline-faint">
            {#each rows as row (row.id)}
                <li class="text-sm">
                    {#if row.change}
                        <button
                            type="button"
                            class="flex w-full items-baseline justify-between gap-4 px-4 py-2.5 text-left hover:bg-surface-sunken"
                            onclick={() => (opened = row)}
                        >
                            {@render body(row)}
                        </button>
                    {:else}
                        <div class="flex items-baseline justify-between gap-4 px-4 py-2.5">
                            {@render body(row)}
                        </div>
                    {/if}
                </li>
            {/each}
        </ul>
    {/if}
</Card>

{#if opened?.change}
    <TaskChangeModal
        {orgId}
        taskId={copies[0].id}
        change={opened.change}
        actor={opened.actor}
        {several}
        {onRestored}
        onClose={() => (opened = null)}
    />
{/if}
