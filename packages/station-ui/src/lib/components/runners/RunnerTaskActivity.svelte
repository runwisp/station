<!--
  Task activity, the runner detail centerpiece (both types). One row per task
  showing its LATEST run, failing first, so "what needs attention" reads at a
  glance. A row opens the task; Run now dispatches and jumps to the run.
  Cluster adds a Distribution column (fan-out / balanced); a host hides it.
-->

<script lang="ts">
    import { ChevronRight, Play, PowerOff, ArrowLeftRight, List } from "@lucide/svelte";
    import { AlertDialog, Card, Badge, Button, DataGrid, TickingNow } from "@runwisp/ui";
    import { formatDuration } from "@runwisp/ui/utils/format.js";
    import { formatRelativeCompact } from "@runwisp/ui";
    import type { RunnerTask } from "./types.js";
    import CursorPager, { pagerVisible } from "../crud/CursorPager.svelte";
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
        /** A task with parameters (hasParams) goes to its page to ask for them. */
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

    // The card's own width: beside the sidebar or on a phone it keeps the
    // task and its latest run (with when, under it), and Run goes icon-only.
    // 0 until measured, read as wide.
    let cardWidth = $state(0);
    const wide = $derived(cardWidth === 0 || cardWidth >= 640);

    // Ticks the When column without a refetch.
    const clock = new TickingNow(1000);
    $effect(() => clock.start());

    // A run still going has no duration yet.
    const ACTIVE = new Set(["running", "dispatched", "stopping", "pending"]);

    // Run now on an offline runner only queues the run; say so before, as the
    // task page does (which also confirms a task with parameters).
    let queueTask = $state<RunnerTask | null>(null);
    let queueOpen = $state(false);
    function requestRun(task: RunnerTask) {
        if (offline && !task.hasParams) {
            queueTask = task;
            queueOpen = true;
        } else void runTask(task);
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
    <!-- w-0 min-w-full: a long name truncates instead of breaking at hyphens. -->
    <div class="flex w-0 min-w-full items-center gap-2">
        <span
            class="truncate font-medium"
            class:text-on-surface={task.enabled}
            class:text-on-surface-muted={!task.enabled}
            title={task.name}>{task.displayName}</span
        >
        {#if !task.enabled}
            <span
                class="shrink-0"
                title="Disabled: no scheduled or triggered runs. Run now still works."
            >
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
    <div class="whitespace-nowrap">
        {@render latestState(task)}
        {#if !wide && task.lastRunAt && task.kind !== "service"}
            <div class="text-on-surface-muted pl-3.5 text-xs">{@render whenCell(task)}</div>
        {/if}
    </div>
{/snippet}

{#snippet latestState(task: RunnerTask)}
    {#if task.kind === "service"}
        {@const st = serviceListState(task.serviceStatus)}
        <span class="flex items-center gap-2 {st.tone}">
            <span class="h-1.5 w-1.5 rounded-full {st.dot}"></span>
            <span class="font-medium">{st.label}</span>
        </span>
    {:else if task.lastRunStatus}
        <!-- The same dot and ink as the runs and tasks tables. -->
        {@const d = getStatusDisplay(task.lastRunStatus)}
        <span class="flex items-center gap-2 {d.textColor}" title={d.description}>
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
        <!-- The task column's 100% width squeezes this one; keep "3h ago" whole. -->
        <span class="whitespace-nowrap">{formatRelativeCompact(task.lastRunAt, clock.now)} ago</span
        >
    {:else}
        <span class="text-on-surface-faint">—</span>
    {/if}
{/snippet}

{#snippet durationCell(task: RunnerTask)}
    {#if ACTIVE.has(task.lastRunStatus ?? "")}
        <span class="text-on-surface-faint">—</span>
    {:else if task.lastRunDurationMs != null}
        <span class="whitespace-nowrap">{formatDuration(task.lastRunDurationMs)}</span>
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
                    requestRun(task);
                }}
            >
                {#snippet icon()}<Play size={13} />{/snippet}
                {#if wide}Run{/if}
            </Button>
        {/if}
        <!-- Persistent drill-in: the whole row navigates, and this chevron makes
             that obvious. Kept a real button for keyboard access. -->
        <button
            class="text-on-surface-faint group-hover:text-on-surface hover:bevel-neutral rounded-[3px] p-1"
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

<div bind:clientWidth={cardWidth}>
    <Card padding="none" class="overflow-hidden">
        <div class="flex items-center justify-between gap-3 px-5 pt-5 pb-4">
            <h3 class="text-on-surface text-sm font-semibold">Task activity</h3>
            {#if offline}
                <span class="text-warning text-sm">Offline: runs are paused.</span>
            {/if}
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
            <!-- First column lines up with the card's title. -->
            <DataGrid
                footer={pagerVisible(pages, tasks.length) ? pager : undefined}
                bare
                compact
                class="[&_td:first-child]:pl-5 [&_th:first-child]:pl-5"
                emptyMessage="No tasks yet. They appear when a daemon syncs its config, or when you create one under Tasks."
                rowKey="id"
                data={tasks}
                onRowClick={(task) => onOpenTask?.(task)}
                columns={[
                    { key: "name", label: "Task", width: "100%", render: taskCell },
                    { key: "latest", label: "Latest run", render: latestCell },
                    ...(wide
                        ? [
                              { key: "when", label: "When", width: "130px", render: whenCell },
                              {
                                  key: "duration",
                                  label: "Duration",
                                  width: "120px",
                                  render: durationCell,
                              },
                          ]
                        : []),
                    ...(wide && showDistribution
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
            </DataGrid>
        {/if}
    </Card>
</div>

{#snippet pager()}
    <CursorPager {pages} count={tasks.length} bind:pageSize={pages.pageSize} />
{/snippet}

<AlertDialog
    bind:open={queueOpen}
    title="The runner is offline"
    description="The run will wait until the runner reconnects, then start."
    confirmLabel="Queue run"
    confirmVariant="primary"
    cancelLabel="Cancel"
    onConfirm={() => void (queueTask && runTask(queueTask))}
/>
