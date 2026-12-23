<!-- The tasks list's Task column: icon, runner/name, state badges, group. -->
<script lang="ts">
    import { taskRef } from "@runwisp/station-common";
    import { Badge, formatAge } from "@runwisp/ui";
    import {
        Zap,
        CalendarClock,
        ArrowLeftRight,
        Trash2,
        Infinity as InfinityIcon,
    } from "@lucide/svelte";
    import TaskRef from "./TaskRef.svelte";
    import type { TaskRow } from "./types.js";
    import { copiesOf } from "./task-rows.js";
    import { getStatusDisplay, serviceListState } from "./status-display.js";

    let {
        row,
        wide,
        starting,
        runnerOffline,
        now,
    }: {
        row: TaskRow;
        /** A narrow list has no other columns: the state and runner go under the name. */
        wide: boolean;
        /** Run now was pressed and the run hasn't opened yet. */
        starting: boolean;
        runnerOffline: boolean;
        now: Date;
    } = $props();

    // What the Schedule and Last run columns say when there is room for them:
    // how a service is doing, or how a task's last run went.
    const narrowState = $derived.by(() => {
        if (wide || row.deletedAt) return null;
        if (starting) return { label: "Starting…", tone: "text-primary", dot: "bg-primary" };
        if (row.kind === "service") return serviceListState(row.serviceStatus, runnerOffline);
        if (!row.lastRunStatus) return null;
        const s = getStatusDisplay(row.lastRunStatus);
        return { label: s.label, tone: s.textColor, dot: s.dotColor };
    });

    // A task on several runners names them: "web-1, web-2 +1".
    const runners = $derived(copiesOf(row).map((c) => c.runnerId));
    const runnersLabel = $derived(
        runners.length > 2
            ? `${runners.slice(0, 2).join(", ")} +${runners.length - 2}`
            : runners.join(", "),
    );
    const fanOut = $derived(row.kind !== "service" && row.distribution === "fan-out");
    // The daemon files an ungrouped TOML task under "Tasks" and an ungrouped
    // service under "Services"; that fallback names no group, so hide it.
    const group = $derived(
        row.group === (row.kind === "service" ? "Services" : "Tasks") ? "" : row.group,
    );
</script>

<!-- min-w-52 holds the column open (wide enough for a runner/task pair)
     past phone width; the w-0 link inside fills it and truncates a long name
     instead of widening the table. -->
<div class="sm:min-w-52">
    <!-- A real link, so middle-click and "open in new tab" work. -->
    <a
        href={runners.length > 1 ? `/tasks/${row.id}?runners=all` : `/tasks/${row.id}`}
        class="flex w-0 min-w-full cursor-pointer items-start gap-2.5 text-left hover:opacity-75"
        title={runners.length > 1
            ? `${row.name} on ${runners.join(", ")}`
            : taskRef(row.runnerId, row.name)}
    >
        <!-- A bare glyph on the name's line: the Schedule column spells the kind out. -->
        <span
            class="text-on-surface-faint mt-0.5 shrink-0"
            class:opacity-60={row.deletedAt || !row.enabled}
        >
            {#if row.kind === "service"}
                <InfinityIcon size={16} />
            {:else if row.scheduleSummary}
                <CalendarClock size={16} />
            {:else}
                <Zap size={16} />
            {/if}
        </span>
        <div class="min-w-0 flex-1">
            <div
                class="text-on-surface flex items-center gap-2 truncate font-medium"
                class:text-on-surface-muted={row.deletedAt || !row.enabled}
            >
                {#if !wide}
                    <!-- No room for both on one line: the runner goes below. -->
                    <span class="min-w-0 truncate">{row.displayName}</span>
                {:else if runners.length > 1}
                    <span class="flex min-w-0 items-baseline gap-2">
                        <span class="truncate">{row.displayName}</span>
                        <span class="text-on-surface-muted shrink-0 text-xs font-normal"
                            >{runnersLabel}</span
                        >
                    </span>
                {:else}
                    <TaskRef runnerId={row.runnerId} name={row.displayName} fullName={row.name} />
                {/if}
                {#if row.deletedAt}
                    <Badge variant="warning" size="sm">
                        {#snippet children()}
                            <Trash2 size={11} /> Removed {formatAge(row.deletedAt as Date, now)}
                        {/snippet}
                    </Badge>
                {:else if !row.enabled}
                    <Badge variant="default" size="sm">Disabled</Badge>
                {/if}
            </div>
            <!-- runwisp.toml is the norm; only a Station-defined task is marked.
                 Load balanced is the default and says nothing; only fan-out is marked.
                 Every daemon runs a service, so distribution only applies to tasks.
                 The description closes the line, cut to fit (full text on hover). -->
            {#if !wide || group || row.source === "station" || fanOut || row.description}
                <div class="text-on-surface-faint mt-0.5 flex min-w-0 items-center gap-2 text-xs">
                    {#if narrowState}
                        <span class="flex shrink-0 items-center gap-1.5 {narrowState.tone}">
                            <span class="h-1.5 w-1.5 shrink-0 rounded-full {narrowState.dot}"
                            ></span>
                            {narrowState.label}
                        </span>
                    {/if}
                    {#if !wide}
                        <span class="text-on-surface-muted min-w-0 truncate">{runnersLabel}</span>
                    {/if}
                    {#if fanOut}
                        <span class="flex shrink-0 items-center gap-1">
                            <ArrowLeftRight size={10} /> Fan-out
                        </span>
                    {/if}
                    {#if row.source === "station"}
                        <Badge variant="default" size="sm">Station</Badge>
                    {/if}
                    {#if group}<span class="shrink-0">{group}</span>{/if}
                    {#if wide && group && row.description}<span aria-hidden="true">·</span>{/if}
                    {#if wide && row.description}
                        <span class="text-on-surface-muted truncate" title={row.description}
                            >{row.description}</span
                        >
                    {/if}
                </div>
            {/if}
        </div>
    </a>
</div>
