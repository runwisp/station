<!-- The tasks list's Task column: icon, runner/name, state badges, group. -->
<script lang="ts">
    import { taskRef } from "@runwisp/station-common";
    import { Badge, formatRelativeTime } from "@runwisp/ui";
    import {
        Zap,
        CalendarClock,
        ArrowLeftRight,
        Trash2,
        Infinity as InfinityIcon,
    } from "@lucide/svelte";
    import TaskRef from "./TaskRef.svelte";
    import type { TaskRow } from "./types.js";

    let { row, now }: { row: TaskRow; now: Date } = $props();

    const fanOut = $derived(row.kind !== "service" && row.distribution === "fan-out");
    // The daemon files an ungrouped TOML task under "Tasks" and an ungrouped
    // service under "Services"; that fallback names no group, so hide it.
    const group = $derived(
        row.group === (row.kind === "service" ? "Services" : "Tasks") ? "" : row.group,
    );
</script>

<!-- min-w-52 holds the column open (wide enough for a runner/task pair);
     the w-0 button inside fills it and truncates a long name instead of
     widening the table. -->
<div class="min-w-52">
    <!-- A real link, so middle-click and "open in new tab" work. -->
    <a
        href="/tasks/{row.id}"
        class="flex w-0 min-w-full cursor-pointer items-center gap-3 text-left transition-opacity hover:opacity-75"
        title={taskRef(row.runnerId, row.name)}
    >
        <div
            class="border-outline bg-surface text-on-surface-muted flex h-9 w-9 shrink-0 items-center justify-center rounded-md border"
            class:opacity-60={row.deletedAt || !row.enabled}
        >
            {#if row.kind === "service"}
                <InfinityIcon size={18} />
            {:else if row.scheduleSummary}
                <CalendarClock size={18} />
            {:else}
                <Zap size={18} />
            {/if}
        </div>
        <div class="min-w-0 flex-1">
            <div
                class="text-on-surface flex items-center gap-2 truncate font-medium"
                class:text-on-surface-muted={row.deletedAt || !row.enabled}
            >
                <TaskRef runnerId={row.runnerId} name={row.displayName} fullName={row.name} />
                {#if row.deletedAt}
                    <span
                        title="Removed from the runner's runwisp.toml. It doesn't run, comes back with its runs if the TOML declares it again, and is deleted a week after removal."
                    >
                        <Badge variant="warning" size="sm">
                            {#snippet children()}
                                <Trash2 size={11} /> Removed {formatRelativeTime(
                                    row.deletedAt as Date,
                                    now,
                                )}
                            {/snippet}
                        </Badge>
                    </span>
                {:else if !row.enabled}
                    <Badge
                        variant="default"
                        size="sm"
                        tooltip="No scheduled or triggered runs. Run now still works."
                        >Disabled</Badge
                    >
                {/if}
            </div>
            <!-- runwisp.toml is the norm; only a Station-defined task is marked.
                 Load balanced is the default and says nothing; only fan-out is marked.
                 Every daemon runs a service, so distribution only applies to tasks. -->
            {#if group || row.source === "station" || fanOut}
                <div class="text-on-surface-faint mt-0.5 flex items-center gap-2 text-xs">
                    {#if fanOut}
                        <span class="text-primary flex items-center gap-1">
                            <ArrowLeftRight size={10} /> Fan-out
                        </span>
                    {/if}
                    {#if row.source === "station"}
                        <Badge variant="default" size="sm" tooltip="Created in Station"
                            >Station</Badge
                        >
                    {/if}
                    {#if group}<span class="truncate">{group}</span>{/if}
                </div>
            {/if}
        </div>
    </a>
</div>
