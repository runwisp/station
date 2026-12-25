<script lang="ts">
    import Eyebrow from "../Eyebrow.svelte";
    import { Trash, ChevronDown } from "@lucide/svelte";
    import { Button, Badge, TimezoneSelect, Toggle } from "@runwisp/ui";
    import CronField from "./CronField.svelte";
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
    class="group relative rounded-[3px] border {schedule.enabled
        ? 'border-outline bg-surface-raised hover:border-outline-hover'
        : 'border-outline bg-surface/50 hover:border-outline'}"
>
    <div class="flex w-full items-center justify-between p-4">
        <button
            class="focus-visible:ring-ring flex flex-1 items-center gap-4 rounded-[3px] text-left focus:outline-none focus-visible:ring-2"
            onclick={onToggle}
        >
            <div class="min-w-0 flex-1">
                <div class="flex flex-wrap items-center gap-2">
                    <Eyebrow as="span">Schedule {index + 1}</Eyebrow>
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

            <Toggle
                size="sm"
                label="Active"
                checked={schedule.enabled}
                onchange={(checked) => {
                    schedule.enabled = checked;
                }}
            />

            <button
                type="button"
                class="focus-visible:ring-ring text-on-surface-faint rounded-[3px] focus:outline-none focus-visible:ring-2 focus-visible:ring-offset-2 {isOpen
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
        <div class="border-outline-faint border-t px-4 pt-4 pb-6">
            <div class="grid grid-cols-1 gap-6 md:grid-cols-3">
                <div class="col-span-1 md:col-span-2">
                    <CronField bind:value={schedule.cron} timezone={schedule.timezone || "UTC"} />
                </div>
                <div class="col-span-1 md:col-span-1">
                    <TimezoneSelect bind:value={schedule.timezone} />
                </div>
            </div>

            <div class="mt-6 flex items-center justify-end">
                <Button variant="ghost" size="sm" onclick={onRemove}>
                    {#snippet icon()}<Trash size={16} />{/snippet} Remove schedule
                </Button>
            </div>
        </div>
    {/if}
</div>
