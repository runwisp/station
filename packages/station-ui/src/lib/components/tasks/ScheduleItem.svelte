<script lang="ts">
    import { Trash, Clock, ChevronDown, Play, Pause } from "@lucide/svelte";
    import { Button, Badge, TimezoneSelect, CronInput, Toggle } from "@runwisp/ui";
    import type { TaskSchedule } from "./types.js";
    import {
        formatRelativeDate,
        formatAbsoluteDate,
        getExplanation,
        zoneSuffix,
    } from "./schedule-format.js";

    let { schedule, index, isOpen, onToggle, onRemove } = $props<{
        schedule: TaskSchedule;
        index: number;
        isOpen: boolean;
        onToggle: () => void;
        onRemove: () => void;
    }>();

    const explanation = $derived(getExplanation(schedule.cron));
    const nextRunLabel = $derived(
        schedule.enabled ? formatRelativeDate(schedule.nextRunAt) : "Paused",
    );
    // An empty timezone is evaluated as UTC by the scheduler.
    const nextRunAbsolute = $derived(
        formatAbsoluteDate(schedule.nextRunAt, schedule.timezone || "UTC"),
    );
</script>

<div
    class="group relative rounded-md border transition-all duration-200 {schedule.enabled
        ? 'border-outline bg-surface-raised hover:border-outline-hover'
        : 'border-outline bg-surface/50 hover:border-outline'}"
>
    <div class="flex w-full items-center justify-between p-4">
        <button
            class="focus-visible:ring-ring flex flex-1 items-center gap-4 rounded-sm text-left focus:outline-none focus-visible:ring-2"
            onclick={onToggle}
        >
            <div
                class="flex h-10 w-10 shrink-0 items-center justify-center rounded-md transition-colors {schedule.enabled
                    ? 'bg-success-soft text-success-soft-text group-hover:bg-success-soft'
                    : 'bg-surface-sunken text-on-surface-faint group-hover:bg-surface-sunken'}"
            >
                <Clock size={20} />
            </div>
            <div class="min-w-0 flex-1">
                <div class="flex flex-wrap items-center gap-2">
                    <span
                        class="text-on-surface-muted text-xs font-semibold tracking-wider uppercase"
                    >
                        Schedule {index + 1}
                    </span>
                    {#if explanation === "Invalid schedule"}
                        <Badge variant="danger" size="sm">Invalid</Badge>
                    {/if}
                </div>
                <div class="text-on-surface mt-0.5 font-mono text-sm font-semibold">
                    {schedule.cron || "No cron expression set"}
                </div>
                <!-- Always names the zone it evaluates in: the editor is where
                     "At 06:00 AM" gets set, so it must never read as local. -->
                <div class="text-on-surface-muted text-sm">
                    {explanation}{zoneSuffix(schedule.cron, schedule.timezone, true)}
                </div>
            </div>
        </button>

        <div class="flex shrink-0 items-center gap-3">
            {#if !isOpen && schedule.enabled}
                <div class="hidden text-right sm:block">
                    <div class="text-on-surface-muted text-xs font-medium">Next run</div>
                    <div class="text-on-surface text-sm">{nextRunLabel}</div>
                    {#if nextRunAbsolute}
                        <div class="text-on-surface-faint text-xs">{nextRunAbsolute}</div>
                    {/if}
                </div>
            {/if}

            <div
                class="flex items-center gap-2 rounded-full px-2 py-1 {schedule.enabled
                    ? 'bg-success-soft'
                    : 'bg-surface-sunken'}"
                onclick={(e) => e.stopPropagation()}
                onkeydown={(e) => e.stopPropagation()}
                role="presentation"
            >
                <span
                    class="text-xs font-medium {schedule.enabled
                        ? 'text-success-soft-text'
                        : 'text-on-surface-muted'}"
                >
                    {#if schedule.enabled}
                        <Play size={12} class="mb-0.5 inline" /> Active
                    {:else}
                        <Pause size={12} class="mb-0.5 inline" /> Paused
                    {/if}
                </span>
                <Toggle
                    size="sm"
                    checked={schedule.enabled}
                    onchange={(checked) => {
                        schedule.enabled = checked;
                    }}
                />
            </div>

            <button
                type="button"
                class="focus-visible:ring-ring text-on-surface-faint rounded transition-transform duration-200 focus:outline-none focus-visible:ring-2 focus-visible:ring-offset-2 {isOpen
                    ? 'rotate-180'
                    : ''}"
                aria-label={isOpen ? "Collapse schedule" : "Expand schedule"}
                aria-expanded={isOpen}
                onclick={onToggle}
            >
                <ChevronDown size={20} />
            </button>
        </div>
    </div>

    {#if isOpen}
        <div
            class="animate-in slide-in-from-top-2 fade-in border-outline-faint border-t px-4 pt-4 pb-6 duration-200"
        >
            <div class="grid grid-cols-1 gap-6 md:grid-cols-3">
                <div class="col-span-1 md:col-span-2">
                    <CronInput bind:value={schedule.cron} timezone={schedule.timezone || "UTC"} />
                </div>
                <div class="col-span-1 md:col-span-1">
                    <TimezoneSelect
                        bind:value={schedule.timezone}
                        hint="Schedule follows this timezone."
                    />
                </div>
            </div>

            <div class="mt-6 flex items-center justify-end">
                <Button
                    variant="ghost"
                    size="sm"
                    class="text-danger hover:bg-danger-soft hover:text-danger-soft-text"
                    onclick={onRemove}
                >
                    {#snippet icon()}<Trash size={16} />{/snippet} Remove schedule
                </Button>
            </div>
        </div>
    {/if}
</div>
