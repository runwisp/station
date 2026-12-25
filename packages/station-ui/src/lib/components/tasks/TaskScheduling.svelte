<script lang="ts">
    import { AccordionItem, Select, Input } from "@runwisp/ui";
    import DurationField from "../DurationField.svelte";
    import TaskSchedules from "./TaskSchedules.svelte";
    import Overridable from "./Overridable.svelte";
    import type { TaskEditFields } from "./task-detail-state.js";
    import { countError } from "./form-problem.js";
    import type { TaskSchedule } from "./types.js";

    let {
        form = $bindable(),
        schedules = $bindable([]),
    }: { form: TaskEditFields; schedules: TaskSchedule[] } = $props();

    // Recovery is advanced and rarely touched; expand it only when something is
    // already configured so an existing setup is visible on load.
    let recoveryOpen = $state(
        form.catchUp != null || form.maxCatchUpRuns != null || form.jitter != null,
    );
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
                <span class="text-on-surface text-sm font-medium">Schedule recovery</span>
            {/snippet}
            <div class="space-y-6">
                <div class="grid grid-cols-1 gap-6 sm:grid-cols-2">
                    <Overridable field="catchUp">
                        <Select
                            label="On missed ticks"
                            bind:value={form.catchUp}
                            placeholder="Latest (default)"
                            options={[
                                {
                                    value: "latest",
                                    label: "Latest",
                                    description: "Run once to catch up the backlog.",
                                },
                                {
                                    value: "all",
                                    label: "All",
                                    description: "Run once per missed tick.",
                                },
                                {
                                    value: "skip",
                                    label: "Skip",
                                    description: "Drop the backlog, resume on schedule.",
                                },
                            ]}
                        />
                    </Overridable>
                    {#if form.catchUp === "all"}
                        <Overridable field="maxCatchUpRuns">
                            <Input
                                type="number"
                                label="Max catch-up runs"
                                min={1}
                                bind:value={form.maxCatchUpRuns}
                                bind:error={
                                    () => countError("maxCatchUpRuns", form.maxCatchUpRuns),
                                    () => {}
                                }
                                placeholder="100"
                            />
                        </Overridable>
                    {/if}
                    <Overridable field="jitter">
                        <DurationField
                            label="Start jitter"
                            bind:value={form.jitter}
                            placeholder="None"
                        />
                    </Overridable>
                </div>
            </div>
        </AccordionItem>
    {/if}
</div>
