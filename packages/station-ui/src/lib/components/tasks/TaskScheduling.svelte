<script lang="ts">
    import { LifeBuoy, RotateCcwClock, ListChecks, SkipForward } from "@lucide/svelte";
    import { AccordionItem, Select, Input, DurationInput } from "@runwisp/ui";
    import TaskSchedules from "./TaskSchedules.svelte";
    import Overridable from "./Overridable.svelte";
    import type { TaskSchedule, CatchUpPolicy } from "./types.js";

    let {
        schedules = $bindable([]),
        catchUp = $bindable(),
        maxCatchUpRuns = $bindable(),
        jitter = $bindable(),
    } = $props<{
        schedules: TaskSchedule[];
        catchUp?: CatchUpPolicy;
        maxCatchUpRuns?: number | null;
        jitter?: number | null;
    }>();

    // Recovery is advanced and rarely touched; expand it only when something is
    // already configured so an existing setup is visible on load.
    let recoveryOpen = $state(catchUp != null || maxCatchUpRuns != null || jitter != null);
</script>

<div class="max-w-4xl space-y-6">
    <Overridable field="schedules">
        <TaskSchedules bind:schedules />
    </Overridable>

    <!-- Schedule recovery: what to do with ticks missed during downtime.
         Nothing to recover without a schedule, unless it's already set. -->
    {#if schedules.length > 0 || recoveryOpen}
        <AccordionItem variant="framed" bind:open={recoveryOpen}>
            {#snippet title()}
                <span class="flex items-center gap-2.5">
                    <LifeBuoy size={16} class="text-on-surface-faint" />
                    <span class="text-on-surface text-sm font-medium">Schedule recovery</span>
                    <span class="text-on-surface-faint text-xs"
                        >Missed ticks &amp; start jitter</span
                    >
                </span>
            {/snippet}
            <div class="space-y-6">
                <p class="text-on-surface-muted text-sm">
                    What to do with cron ticks missed while the scheduler or runner was offline
                    (separate from the automatic retry of an offline runner's queue).
                </p>
                <div class="grid grid-cols-1 gap-6 sm:grid-cols-2">
                    <Overridable field="catchUp">
                        <Select
                            label="On missed ticks"
                            bind:value={catchUp}
                            placeholder="Latest (default)"
                            options={[
                                {
                                    value: "latest",
                                    label: "Latest",
                                    icon: RotateCcwClock,
                                    description: "Run once to catch up the backlog.",
                                },
                                {
                                    value: "all",
                                    label: "All",
                                    icon: ListChecks,
                                    description: "Run once per missed tick.",
                                },
                                {
                                    value: "skip",
                                    label: "Skip",
                                    icon: SkipForward,
                                    description: "Drop the backlog, resume on schedule.",
                                },
                            ]}
                            hint="Defaults to latest when unset."
                        />
                    </Overridable>
                    {#if catchUp === "all"}
                        <Overridable field="maxCatchUpRuns">
                            <Input
                                type="number"
                                label="Max catch-up runs"
                                bind:value={maxCatchUpRuns}
                                placeholder="100"
                                hint="Cap on catch-up runs; oldest missed ticks are dropped first."
                            />
                        </Overridable>
                    {/if}
                    <Overridable field="jitter">
                        <DurationInput
                            label="Start jitter"
                            bind:value={jitter}
                            placeholder="None"
                            hint="Spread each fire by a random offset up to this window so tasks sharing a fire time don't all start at once. Never delays a manual run."
                        />
                    </Overridable>
                </div>
            </div>
        </AccordionItem>
    {/if}
</div>
