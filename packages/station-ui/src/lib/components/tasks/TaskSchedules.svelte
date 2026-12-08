<script lang="ts">
    import { CalendarClock, Plus } from "@lucide/svelte";
    import { Button, Badge } from "@runwisp/ui";
    import { untrack } from "svelte";
    import { SvelteSet } from "svelte/reactivity";
    import type { TaskSchedule } from "./types.js";
    import ScheduleItem from "./ScheduleItem.svelte";
    import { toTimestamp, formatRelativeDate } from "./schedule-format.js";

    let { schedules = $bindable([]) } = $props<{ schedules: TaskSchedule[] }>();

    let openItems = new SvelteSet<string>();
    let initialized = $state(false);

    const pausedCount = $derived(schedules.filter((s: TaskSchedule) => !s.enabled).length);
    const allExpanded = $derived(
        schedules.length > 0 && schedules.every((s: TaskSchedule) => openItems.has(s.id)),
    );

    const nextUpcoming = $derived.by(() => {
        let best: TaskSchedule | undefined;
        let bestTime = Infinity;
        for (const s of schedules) {
            if (!s.enabled) continue;
            const t = toTimestamp(s.nextRunAt);
            if (typeof t === "number" && t < bestTime) {
                best = s;
                bestTime = t;
            }
        }
        return best;
    });

    function pruneSetEntries(values: SvelteSet<string>, validIds: Set<string>): void {
        for (const id of values) {
            if (!validIds.has(id)) {
                values.delete(id);
            }
        }
    }

    // Auto-expand first schedule(s) on initial load
    $effect(() => {
        if (initialized || schedules.length === 0) return;
        for (const s of schedules.length <= 2 ? schedules : [schedules[0]]) {
            openItems.add(s.id);
        }
        initialized = true;
    });

    // Prune stale IDs. Only the set of schedule IDs is tracked; the pruning is
    // untracked so this effect never re-runs in response to its own writes to
    // openItems (which would otherwise trigger effect_update_depth_exceeded).
    $effect(() => {
        const ids: Set<string> = new Set(schedules.map((schedule: TaskSchedule) => schedule.id));
        untrack(() => pruneSetEntries(openItems, ids));
    });

    function toggleItem(id: string) {
        if (openItems.has(id)) openItems.delete(id);
        else openItems.add(id);
    }

    function addSchedule() {
        const newId = `01${Math.random().toString(36).substring(2, 10).toUpperCase()}`;
        schedules = [
            ...schedules,
            {
                id: newId,
                cron: "0 0 * * *",
                enabled: true,
                input: "{}",
                timezone: Intl.DateTimeFormat().resolvedOptions().timeZone || "UTC",
                nextRunAt: null,
            },
        ];
        openItems.add(newId);
    }

    function removeSchedule(id: string) {
        schedules = schedules.filter((item: TaskSchedule) => item.id !== id);
        openItems.delete(id);
    }
</script>

<div class="max-w-4xl space-y-6">
    <div class="flex flex-col gap-4 sm:flex-row sm:items-start sm:justify-between">
        <div>
            <h3
                data-rw-heading
                class="text-on-surface-muted flex items-center gap-2 font-mono text-xs font-medium tracking-[0.14em] uppercase"
            >
                <CalendarClock size={16} /> Schedules
            </h3>
            <p class="text-on-surface-muted mt-1 text-sm">
                Define when this task should run automatically.
            </p>

            {#if pausedCount > 0 || nextUpcoming}
                <div class="mt-3 flex flex-wrap items-center gap-2">
                    {#if pausedCount > 0}
                        <Badge variant="warning" size="sm">{pausedCount} paused</Badge>
                    {/if}
                    {#if nextUpcoming}
                        <Badge variant="primary" size="sm">
                            Next run {formatRelativeDate(nextUpcoming.nextRunAt)}
                        </Badge>
                    {/if}
                </div>
            {/if}
        </div>

        <div class="flex items-center gap-2">
            {#if schedules.length > 1}
                <Button
                    variant="ghost"
                    size="sm"
                    onclick={allExpanded
                        ? () => openItems.clear()
                        : () => schedules.forEach((s: TaskSchedule) => openItems.add(s.id))}
                >
                    {allExpanded ? "Collapse all" : "Expand all"}
                </Button>
            {/if}
            <!-- The empty state has its own button; one is enough. -->
            {#if schedules.length > 0}
                <Button variant="secondary" size="sm" onclick={addSchedule}>
                    {#snippet icon()}<Plus size={16} />{/snippet} Add schedule
                </Button>
            {/if}
        </div>
    </div>

    <div class="space-y-4">
        {#each schedules as schedule, index (schedule.id)}
            <ScheduleItem
                {schedule}
                {index}
                isOpen={openItems.has(schedule.id)}
                onToggle={() => toggleItem(schedule.id)}
                onRemove={() => removeSchedule(schedule.id)}
            />
        {/each}

        {#if schedules.length === 0}
            <div
                class="border-outline-hover flex flex-wrap items-center justify-between gap-3 rounded-[3px] border border-dashed px-4 py-3"
            >
                <p class="text-on-surface-muted text-sm">
                    No schedule: runs only when started by hand, through the API or by another task.
                </p>
                <Button variant="secondary" size="sm" onclick={addSchedule}>Add schedule</Button>
            </div>
        {/if}
    </div>
</div>
