<!--
  The run's Details view: everything on record, IDs included, for the rare
  time it is needed (a support ticket, an API call), then its input values
  and its lifecycle timeline. The header keeps only what tells the run apart.
-->
<script lang="ts">
    import { Check, Copy } from "@lucide/svelte";
    import {
        CopyFeedback,
        formatBytes,
        formatDuration,
        RunUsage,
        type FetchUsageFn,
    } from "@runwisp/ui";
    import { taskRef } from "@runwisp/station-common";
    import {
        getEndReasonText,
        getExitCodeText,
        getStatusDisplay,
        triggerLabel,
    } from "./status-display.js";
    import RunTimeline from "./RunTimeline.svelte";
    import type { RunEvent, TaskRun } from "./types.js";

    interface Props {
        run: TaskRun;
        taskName: string;
        taskHref?: string;
        runnerHref?: string;
        retryHref?: string | null;
        retryOf?: string | null;
        inputs?: Record<string, string> | null;
        /** Lifecycle events: queued, sent, started, ended, and any trouble. */
        events?: RunEvent[];
        eventsLoading?: boolean;
        /** Reads the run's CPU and memory history. */
        fetchUsage?: FetchUsageFn;
    }

    let {
        run,
        taskName,
        taskHref,
        runnerHref,
        retryHref = null,
        retryOf = null,
        inputs = null,
        events = [],
        eventsLoading = false,
        fetchUsage,
    }: Props = $props();

    // The chart stays out of sight until it has something to show: many runs
    // are too short to measure, or ran on a daemon that keeps no history.
    let chartedRun = $state<string>();
    const usageRun = $derived({
        id: run.id,
        status: run.status === "running" ? ("running" as const) : ("ended" as const),
        startedAt: run.startedAt.toISOString(),
        createdAt: run.startedAt.toISOString(),
        endedAt: run.finishedAt?.toISOString(),
    });
    const loadUsage: FetchUsageFn = async (id, since) => {
        try {
            const points = (await fetchUsage?.(id, since)) ?? [];
            if (points.length) chartedRun = id;
            return points;
        } catch (err) {
            chartedRun = id;
            throw err;
        }
    };

    const copy = new CopyFeedback(1200);
    const started = $derived(run.hasStarted !== false);
    const inputEntries = $derived(Object.entries(inputs ?? {}));

    interface Row {
        label: string;
        value: string;
        /** A quieter second value after the first: a raw code, a unit. */
        note?: string;
        /** Hover text: what the value means. */
        title?: string;
        href?: string;
        mono?: boolean;
        copy?: boolean;
        tone?: string;
        dot?: string;
    }
    type MaybeRow = Row | false | null | undefined | 0 | "";
    const keep = (rows: MaybeRow[]) => rows.filter((r): r is Row => !!r);

    const status = $derived(getStatusDisplay(run.status));
    const outcome = $derived(
        keep([
            {
                label: "Status",
                value: status.label,
                title: status.description,
                tone: status.textColor,
                dot: status.dotColor,
            },
            { label: "Trigger", value: triggerLabel(run) },
            run.retryAttempt && {
                label: "Retry",
                value: `Attempt ${run.retryAttempt}${retryOf ? ` of ${retryOf}` : ""}`,
                href: retryHref ?? undefined,
            },
            run.runBy && { label: "Run by", value: run.runBy },
            run.stoppedBy && { label: "Stopped by", value: run.stoppedBy },
            started &&
                run.duration > 0 && { label: "Duration", value: formatDuration(run.duration) },
            run.exitCode != null && {
                label: "Exit code",
                value: String(run.exitCode),
                note: getExitCodeText(run.exitCode),
                mono: true,
            },
            run.signal && {
                label: "Signal",
                value: `Killed by ${run.signal}`,
            },
            run.endReason && {
                label: "End reason",
                value: getEndReasonText(run.endReason, null, run.hasStarted === false),
                note: run.endReason,
            },
        ]),
    );
    const resources = $derived(
        keep([
            run.peakMemoryBytes && {
                label: "Peak memory",
                value: formatBytes(run.peakMemoryBytes),
            },
            run.cpuTimeMs && { label: "CPU time", value: formatDuration(run.cpuTimeMs) },
            run.memoryKibSeconds && {
                label: "RAM time",
                value: `${formatBytes((run.memoryKibSeconds * 1024) / 3600)}·h`,
            },
        ]),
    );
    const references = $derived(
        keep([
            { label: "Run ID", value: run.id, mono: true, copy: true },
            { label: "Task", value: taskRef(run.runnerId, taskName), href: taskHref, mono: true },
            run.taskId && { label: "Task ID", value: run.taskId, mono: true, copy: true },
            { label: "Runner", value: run.runnerId, href: runnerHref, mono: true },
        ]),
    );
    const cards = $derived(
        [
            { title: "Outcome", rows: outcome },
            { title: "Resources", rows: resources },
            { title: "References", rows: references },
        ].filter((c) => c.rows.length),
    );

    // `lift`: the columns sit side by side, so each card casts its drop from
    // under every card instead of onto its neighbour (theme.css `lift`).
    const card = "bg-surface-raised relative rounded-[3px] shadow-card lift";
    const cardTitle =
        "text-on-surface-muted border-outline border-b px-4 py-2.5 font-mono text-[11px] font-medium tracking-[0.14em] uppercase";
</script>

{#snippet field(row: Row)}
    <div class="flex min-h-10 items-center gap-4 px-4 py-2 text-sm">
        <dt class="text-on-surface-muted w-28 shrink-0">{row.label}</dt>
        <dd class="m-0 flex min-w-0 flex-1 items-center gap-2" title={row.title}>
            {#if row.dot}
                <span class="size-2 shrink-0 rounded-full {row.dot}"></span>
            {/if}
            {#if row.href}
                <a
                    class="text-primary truncate hover:underline {row.mono
                        ? 'font-mono text-[13px] leading-5'
                        : ''}"
                    href={row.href}>{row.value}</a
                >
            {:else}
                <span
                    class="truncate {row.tone ?? 'text-on-surface'} {row.mono
                        ? 'font-mono text-[13px] leading-5'
                        : ''}">{row.value}</span
                >
            {/if}
            {#if row.note}
                <span class="text-on-surface-faint truncate text-xs">{row.note}</span>
            {/if}
            {#if row.copy}
                <button
                    type="button"
                    class="text-on-surface-faint hover:text-primary ml-auto shrink-0 cursor-pointer"
                    title="Copy {row.label}"
                    aria-label="Copy {row.label}"
                    onclick={() => void copy.copy(row.value, row.label)}
                >
                    {#if copy.isCopied(row.label)}
                        <Check size={14} class="text-success" />
                    {:else}
                        <Copy size={14} />
                    {/if}
                </button>
            {/if}
        </dd>
    </div>
{/snippet}

<div class="mx-auto w-full max-w-5xl space-y-4 p-4 md:p-6">
    {#if fetchUsage && run.hasStarted !== false && (run.status === "running" || run.peakMemoryBytes)}
        <div class={chartedRun === run.id ? "" : "hidden"}>
            <RunUsage run={usageRun} fetchUsage={loadUsage} />
        </div>
    {/if}
    <!-- Columns, not a grid: cards of different heights stack without gaps.
         The times live in the Timeline below, so no Timing card repeats them. -->
    <div class="gap-4 lg:columns-2">
        {#each cards as c (c.title)}
            <section class="{card} mb-4 break-inside-avoid">
                <h2 data-rw-heading class={cardTitle}>{c.title}</h2>
                <dl class="divide-outline m-0 divide-y">
                    {#each c.rows as row (row.label)}
                        {@render field(row)}
                    {/each}
                </dl>
            </section>
        {/each}
    </div>

    {#if inputEntries.length}
        <section class={card}>
            <h2 data-rw-heading class={cardTitle}>Input</h2>
            <dl class="divide-outline m-0 divide-y">
                {#each inputEntries as [key, value] (key)}
                    <div class="flex gap-4 px-4 py-2 font-mono text-xs">
                        <dt class="text-on-surface-muted w-28 shrink-0 truncate" title={key}>
                            {key}
                        </dt>
                        <dd
                            class="text-on-surface m-0 min-w-0 flex-1 break-all whitespace-pre-wrap"
                        >
                            {#if value === ""}<span class="text-on-surface-faint">(empty)</span
                                >{:else}{value}{/if}
                        </dd>
                    </div>
                {/each}
            </dl>
        </section>
    {/if}

    <section class={card}>
        <h2 data-rw-heading class={cardTitle}>Timeline</h2>
        <div class="p-4">
            <RunTimeline {events} loading={eventsLoading} />
        </div>
    </section>
</div>
