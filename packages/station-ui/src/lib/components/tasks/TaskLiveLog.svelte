<!-- Live tab of a long-running task: the current run's status strip and
     its streaming log console. -->
<script lang="ts">
    import { Card, LogConsole } from "@runwisp/ui";
    import { Radio } from "@lucide/svelte";
    import { runNumber } from "@runwisp/station-common";
    import type { FetchLogsFn, LogEvent } from "@runwisp/ui/log-console/types.js";
    import type { TaskRun } from "./types.js";

    let {
        run,
        fetchLogs,
        onRunClick,
    }: {
        run?: TaskRun | null;
        fetchLogs?: FetchLogsFn;
        onRunClick?: (run: TaskRun) => void;
    } = $props();

    let logConsole: { onStream: (event: LogEvent) => void; reset: () => void } | null =
        $state(null);

    export function onStream(event: LogEvent) {
        logConsole?.onStream(event);
    }

    export function reset() {
        logConsole?.reset();
    }
</script>

<Card>
    <div class="flex flex-col" style="min-height: 500px;">
        {#if run}
            <div class="border-outline-faint flex items-center gap-3 border-b px-4 py-3">
                <div class="flex items-center gap-2">
                    {#if run.status === "running"}
                        <div class="bg-info h-2 w-2 animate-pulse rounded-full"></div>
                        <span class="text-info text-sm font-medium">Running</span>
                    {:else if run.status === "pending"}
                        <div class="bg-warning h-2 w-2 rounded-full"></div>
                        <span class="text-warning text-sm font-medium">Queued</span>
                    {:else}
                        <div class="bg-on-surface-faint h-2 w-2 rounded-full"></div>
                        <span class="text-on-surface-muted text-sm font-medium">Stopped</span>
                    {/if}
                </div>
                <span class="text-on-surface-faint text-xs">
                    Run {runNumber(run)}
                </span>
                {#if onRunClick && run}
                    <button
                        class="text-primary ml-auto text-xs hover:underline"
                        onclick={() => onRunClick?.(run)}
                    >
                        View details
                    </button>
                {/if}
            </div>
            {#key run.id}
                <LogConsole bind:this={logConsole} {fetchLogs} class="min-h-[400px] flex-1" />
            {/key}
        {:else}
            <div
                class="text-on-surface-faint flex flex-1 flex-col items-center justify-center gap-3 py-16"
            >
                <Radio size={32} class="opacity-40" />
                <p class="text-sm">No run currently running</p>
                <p class="text-on-surface-faint text-xs">
                    The task will restart automatically when triggered.
                </p>
            </div>
        {/if}
    </div>
</Card>
