<!--
  Task activity, the runner detail centerpiece (both types). One row per task
  showing its LATEST run, failing first, so "what needs attention" reads at a
  glance. A row opens the task; Run now dispatches and jumps to the run.
  Cluster adds a Distribution column (fan-out / balanced); a host hides it.
-->

<script lang="ts">
    import { ChevronRight, Play, PowerOff, ArrowLeftRight, List } from "@lucide/svelte";
    import { Card, Badge, Button, DataGrid, TickingNow } from "@runwisp/ui";
    import { formatDuration } from "@runwisp/ui/utils/format.js";
    import { formatRelativeCompact } from "@runwisp/ui";
    import type { RunnerTask } from "./types.js";
    import CursorPager from "../crud/CursorPager.svelte";
    import type { CursorPages } from "../../utils/cursor-pages.svelte.js";
    import { getStatusDisplay, serviceListState } from "../tasks/status-display.js";

    interface Props {
        /** The page of the runner's tasks on screen, in name order. */
        tasks: RunnerTask[];
        pages: CursorPages;
        /** Show each task's load-balanced / fan-out choice (several daemons). */
        showDistribution?: boolean;
        /** True when the runner has no live connection; runs are paused. */
        offline?: boolean;
        onRunTask?: (task: RunnerTask) => void | Promise<void>;
        onOpenTask?: (task: RunnerTask) => void;
    }

    let {
        tasks,
        pages,
        showDistribution = false,
        offline = false,
        onRunTask,
        onOpenTask,
    }: Props = $props();

    let runningId = $state<string | null>(null);

    // Ticks the When column without a refetch.
    const clock = new TickingNow(1000);
    $effect(() => clock.start());

    // A run still going has no duration yet.
    const ACTIVE = new Set(["running", "dispatched", "stopping", "pending"]);

    // A failing row gets a red edge. A service's row is its supervisor state
    // ("Running 1/1", "Crashing"), not a last run: its instances never finish
    // like a task run does.
    function failing(task: RunnerTask): boolean {
        if (task.kind !== "service")
            return (
                !!task.lastRunStatus &&
                getStatusDisplay(task.lastRunStatus).statusVariant === "failed"
            );
        const label = serviceListState(task.serviceStatus).label;
        return label === "Fatal" || label === "Crashing";
    }

    async function runTask(task: RunnerTask) {
        if (!onRunTask) return;
        runningId = task.id;
        try {
            await onRunTask(task);
        } finally {
            runningId = null;
        }
    }
</script>

{#snippet taskCell(task: RunnerTask)}
    <div class="flex items-center gap-2">
        <span
            class="font-medium"
            class:text-on-surface={task.enabled}
            class:text-on-surface-muted={!task.enabled}
            title={task.name}>{task.displayName}</span
        >
        {#if !task.enabled}
            <span title="Disabled: no scheduled or triggered runs. Run now still works.">
                <Badge variant="default" size="sm">
                    {#snippet children()}
                        <PowerOff size={11} /> Disabled
                    {/snippet}
                </Badge>
            </span>
        {/if}
    </div>
{/snippet}

{#snippet latestCell(task: RunnerTask)}
    {#if task.kind === "service"}
        {@const st = serviceListState(task.serviceStatus)}
        <span class="flex items-center gap-2 {st.tone}">
            <span class="h-1.5 w-1.5 rounded-full {st.dot}"></span>
            <span class="font-medium">{st.label}</span>
        </span>
    {:else if task.lastRunStatus}
        <!-- The same dot and ink as the runs and tasks tables. -->
        {@const d = getStatusDisplay(task.lastRunStatus)}
        <span class="flex items-center gap-2 {d.textColor}">
            <span class="h-1.5 w-1.5 rounded-full {d.dotColor}" class:animate-pulse={d.loading}
            ></span>
            <span class="font-medium">{d.label}</span>
        </span>
    {:else}
        <span class="text-on-surface-faint flex items-center gap-2">
            <span class="bg-on-surface-faint h-1.5 w-1.5 rounded-full"></span>
            <span class="font-medium">Never run</span>
        </span>
    {/if}
{/snippet}

{#snippet whenCell(task: RunnerTask)}
    {#if task.lastRunAt}
        {formatRelativeCompact(task.lastRunAt, clock.now)} ago
    {:else}
        <span class="text-on-surface-faint">—</span>
    {/if}
{/snippet}

{#snippet durationCell(task: RunnerTask)}
    {#if ACTIVE.has(task.lastRunStatus ?? "")}
        <span class="text-on-surface-faint">—</span>
    {:else if task.lastRunDurationMs != null}
        {formatDuration(task.lastRunDurationMs)}
    {:else}
        <span class="text-on-surface-faint">—</span>
    {/if}
{/snippet}

{#snippet distributionCell(task: RunnerTask)}
    {#if task.distribution === "fan-out"}
        <span class="text-primary inline-flex items-center gap-1 text-xs">
            <ArrowLeftRight size={13} /> Fan-out
        </span>
    {:else}
        <span class="text-on-surface-muted inline-flex items-center gap-1 text-xs">
            <List size={13} /> Balanced
        </span>
    {/if}
{/snippet}

{#snippet taskRowAction(task: RunnerTask)}
    <div class="flex items-center justify-end gap-1">
        <!-- A service is always-on, never dispatched as a one-off run. -->
        {#if onRunTask && task.kind !== "service"}
            <!-- Always shown: a hover-only button is out of reach on touch. -->
            <Button
                variant="ghost"
                size="sm"
                class="h-8 gap-1 px-2"
                title="Run now"
                aria-label="Run {task.displayName} now"
                loading={runningId === task.id}
                onclick={(e: MouseEvent) => {
                    e.stopPropagation();
                    runTask(task);
                }}
            >
                {#snippet icon()}<Play size={13} />{/snippet}
                Run
            </Button>
        {/if}
        <!-- Persistent drill-in: the whole row navigates, and this chevron makes
             that obvious. Kept a real button for keyboard access. -->
        <button
            class="text-on-surface-faint group-hover:text-on-surface hover:bg-surface-sunken rounded-md p-1 transition-colors"
            title="Open task"
            aria-label="Open {task.displayName}"
            onclick={(e: MouseEvent) => {
                e.stopPropagation();
                onOpenTask?.(task);
            }}
        >
            <ChevronRight size={18} />
        </button>
    </div>
{/snippet}

<Card padding="none" class="overflow-hidden">
    <div class="border-outline-faint flex items-center justify-between gap-3 border-b px-4 py-3">
        <div>
            <h3 class="text-on-surface text-sm font-semibold">Task activity</h3>
            <p class="text-on-surface-muted text-xs">
                Latest run per task.{#if offline}
                    {" "}<span class="text-warning">The runner is offline, so runs are paused.</span
                    >
                {/if}
            </p>
        </div>
    </div>

    {#if tasks.length === 0 && pages.index === 0}
        <div class="px-4 py-12 text-center">
            <List size={28} class="text-on-surface-faint mx-auto mb-3" />
            <h4 class="text-on-surface text-sm font-medium">No tasks yet</h4>
            <p class="text-on-surface-muted mt-1 text-xs">
                Tasks assigned to this runner will appear here with their latest run.
            </p>
        </div>
    {:else}
        <DataGrid
            bare
            compact
            emptyMessage="No tasks yet. They appear when a daemon syncs its config, or when you create one under Tasks."
            rowKey="id"
            data={tasks}
            onRowClick={(task) => onOpenTask?.(task)}
            rowClass={(task) => (failing(task) ? "shadow-[inset_3px_0_0_var(--color-danger)]" : "")}
            columns={[
                { key: "name", label: "Task", render: taskCell },
                { key: "latest", label: "Latest run", width: "150px", render: latestCell },
                { key: "when", label: "When", width: "130px", render: whenCell },
                { key: "duration", label: "Duration", width: "120px", render: durationCell },
                ...(showDistribution
                    ? [
                          {
                              key: "distribution",
                              label: "Distribution",
                              width: "150px",
                              render: distributionCell,
                          },
                      ]
                    : []),
            ]}
        >
            {#snippet rowAction(task)}
                {@render taskRowAction(task)}
            {/snippet}
            {#snippet footer()}
                <CursorPager {pages} count={tasks.length} bind:pageSize={pages.pageSize} />
            {/snippet}
        </DataGrid>
    {/if}
</Card>
