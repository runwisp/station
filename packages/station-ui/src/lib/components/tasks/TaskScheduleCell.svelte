<!-- The tasks list's Schedule column: a service's live state, or a task's
     schedule and next run. -->
<script lang="ts">
    import { Badge } from "@runwisp/ui";
    import { formatRelativeTimeWithAbsolute } from "@runwisp/ui/utils/format.js";
    import type { TaskRow } from "./types.js";
    import { serviceListState } from "./status-display.js";
    import { getExplanation, zoneSuffix } from "./schedule-format.js";

    let {
        row,
        runnerOffline,
        now,
    }: {
        row: TaskRow;
        runnerOffline: boolean;
        now: Date;
    } = $props();

    // A next run in the past is due now; a disabled task doesn't fire at all,
    // and one on an offline runner waits for it rather than counting down.
    function nextRunText(row: TaskRow): string {
        if (!row.enabled) return "Paused while disabled";
        if (runnerOffline) return `Next: waits for ${row.runnerId}`;
        if (!row.nextRunAt) return "Next: —";
        if (row.nextRunAt.getTime() <= now.getTime()) return "Next: due now";
        // When the schedule line names its zone ("At 02:00 AM (UTC)"), show the
        // next run's clock time in that zone too, not the browser's.
        const zone = zoneSuffix(row.scheduleSummary ?? "", row.scheduleTimezone)
            ? row.scheduleTimezone || "UTC"
            : undefined;
        return `Next: ${formatRelativeTimeWithAbsolute(row.nextRunAt, now, zone)}`;
    }
</script>

<div class="flex flex-col text-sm">
    {#if row.kind === "service"}
        {@const live = serviceListState(row.serviceStatus, runnerOffline)}
        <!-- Same two lines as a scheduled task: when it runs, then how it's doing. -->
        <span class="text-on-surface whitespace-nowrap">Always on</span>
        <span class="flex items-center gap-1.5 text-xs whitespace-nowrap {live.tone}">
            <span class="h-1.5 w-1.5 shrink-0 rounded-full {live.dot}"></span>
            {live.label}
            {#if row.desiredState === "stopped"}
                <Badge
                    variant="default"
                    size="sm"
                    tooltip="Stopped with Stop; stays down until started again."
                >
                    Stopped by hand
                </Badge>
            {/if}
        </span>
    {:else if row.scheduleSummary}
        <span class="text-on-surface max-w-40 truncate" title={row.scheduleSummary}
            >{getExplanation(row.scheduleSummary)}{zoneSuffix(
                row.scheduleSummary,
                row.scheduleTimezone,
            )}</span
        >
        <span class="text-on-surface-faint text-xs whitespace-nowrap">{nextRunText(row)}</span>
    {:else}
        <span class="text-on-surface-faint italic">Manual only</span>
    {/if}
</div>
