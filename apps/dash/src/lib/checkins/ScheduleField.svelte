<!-- When a ping is expected: an interval, set times, or never. -->
<script lang="ts">
    import { CronInput, Select, TimezoneSelect } from "@runwisp/ui";
    import { DurationField } from "@runwisp/station-ui";
    import { formValid, type ScheduleForm } from "./schedule.js";

    let { form = $bindable(), disabled = false }: { form: ScheduleForm; disabled?: boolean } =
        $props();
</script>

<div class="space-y-4">
    <div class="grid gap-3 sm:grid-cols-2">
        <Select
            label="Schedule"
            bind:value={form.mode}
            {disabled}
            options={[
                { value: "every", label: "Every" },
                { value: "cron", label: "At set times" },
                { value: "none", label: "No schedule" },
            ]}
        />
        {#if form.mode === "every"}
            <DurationField
                bind:value={form.every}
                {disabled}
                label="Interval"
                units={["minutes", "hours", "days"]}
                error={formValid(form) ? undefined : "Enter a time of at least 1 minute"}
            />
        {/if}
    </div>
    {#if form.mode === "cron"}
        <div class="grid gap-3 sm:grid-cols-2">
            <CronInput bind:value={form.cron} timezone={form.timezone} {disabled} />
            <TimezoneSelect bind:value={form.timezone} {disabled} />
        </div>
    {/if}
</div>
