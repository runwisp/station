<script lang="ts">
    import { Spinner, formatAge } from "@runwisp/ui";
    import { formatFullDateTime } from "@runwisp/ui/utils/format.js";
    import { getStatusDisplay } from "./status-display.js";
    import type { TaskRow } from "./types.js";
    import { copiesOf } from "./task-rows.js";

    // The task list's Last run cell.
    let {
        row,
        starting,
        now,
    }: {
        row: TaskRow;
        /** Run now was pressed and the run hasn't opened yet. */
        starting: boolean;
        now: Date;
    } = $props();
    // A folded row's last run may be another copy's.
    const runTaskId = $derived(
        copiesOf(row).find((c) => c.lastRunId === row.lastRunId)?.id ?? row.id,
    );
</script>

<div class="flex items-center gap-2">
    {#if starting}
        <Spinner size="xs" label="" class="text-primary" />
        <span class="text-on-surface-muted text-sm">Starting…</span>
    {:else if row.lastRunStatus}
        {@const status = getStatusDisplay(row.lastRunStatus)}
        <div class="h-2 w-2 shrink-0 rounded-full {status.dotColor}"></div>
        <div class="flex flex-col text-sm whitespace-nowrap">
            {#if row.lastRunId}
                <a
                    href="/tasks/{runTaskId}/runs/{row.lastRunId}"
                    class="{status.textColor} hover:underline">{status.label}</a
                >
            {:else}
                <span class={status.textColor}>{status.label}</span>
            {/if}
            <span
                class="text-on-surface-muted text-xs"
                title={row.lastRunAt ? formatFullDateTime(row.lastRunAt) : undefined}
            >
                {row.lastRunAt ? formatAge(row.lastRunAt, now) : "—"}
            </span>
        </div>
    {:else}
        <span class="text-on-surface-faint text-sm">—</span>
    {/if}
</div>
