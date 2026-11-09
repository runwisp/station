<!--
  The run's header. First row: how it went (the story's headline and its
  clock), then the stepper and the page's actions. Second row: the facts
  that shaped it as label/value pairs, then the views and the console's
  tools. Each fact shows only when it says something.
-->
<script lang="ts">
    import type { Snippet } from "svelte";
    import { formatBytes, formatDuration, formatRelativeCompact } from "@runwisp/ui";
    import {
        formatClockTime,
        formatDayMonth,
        formatFullDateTime,
    } from "@runwisp/ui/utils/format.js";
    import type { RunStory } from "./run-story.js";
    import { slowerThanUsual } from "./run-context.js";
    import { triggerLabel } from "./status-display.js";
    import type { RunView, TaskRun } from "./types.js";

    interface Props {
        run: TaskRun;
        story: RunStory;
        /** The story's clock, live: the run's duration, or the wait since it was queued. */
        clockMs: number;
        /** Drives the start's "3h ago". */
        now: Date;
        /** The task's time limit in ms, shown while running. */
        timeoutMs?: number | null;
        /** Usual duration of the task's successful runs. */
        usualMs?: number | null;
        /** The page of the run this one retries. */
        retryHref?: string | null;
        /** Number of the run this one retried ("#41"), when known. */
        retryOf?: string | null;
        views: { id: RunView; label: string }[];
        activeView: RunView;
        /** The run's runner page. */
        runnerHref?: string | null;
        /** The live process, for a running service instance. */
        pid?: number | null;
        tools?: Snippet;
        /** Prev/next run stepper, before the actions. */
        nav?: Snippet;
        actions?: Snippet;
    }

    let {
        run,
        story,
        clockMs,
        now,
        timeoutMs = null,
        usualMs = null,
        retryHref = null,
        retryOf = null,
        views,
        activeView = $bindable(),
        runnerHref = null,
        pid = null,
        tools,
        nav,
        actions,
    }: Props = $props();

    const TONE: Record<RunStory["tone"], { icon: string; text: string; wash: string }> = {
        calm: { icon: "text-success", text: "text-on-surface", wash: "" },
        info: { icon: "text-primary", text: "text-on-surface", wash: "" },
        muted: { icon: "text-on-surface-muted", text: "text-on-surface", wash: "" },
        warn: {
            icon: "text-warning",
            text: "text-warning-soft-text",
            wash: "var(--color-warning-surface)",
        },
        danger: { icon: "text-danger", text: "text-danger", wash: "var(--color-danger-surface)" },
    };
    const tone = $derived(TONE[story.tone]);
    const Icon = $derived(story.icon);
    const exitCode = $derived(
        // Negative codes are the daemon's "no real exit code" markers (killed
        // by a signal, cleaned up after a crash); the reason line covers them.
        story.showExit && typeof run.exitCode === "number" && run.exitCode > 0
            ? run.exitCode
            : null,
    );

    const started = $derived(run.hasStarted !== false);
    const active = $derived(story.clock === "run" && story.busy);
    // Queue wait: from the moment it was queued until it started.
    const waitedMs = $derived(
        started && run.createdAt ? run.startedAt.getTime() - run.createdAt.getTime() : 0,
    );
    const slow = $derived(story.clock === "run" && !active && slowerThanUsual(clockMs, usualMs));

    interface Fact {
        label: string;
        text: string;
        /** Muted note after the value ("3h ago"). */
        sub?: string;
        title?: string;
        href?: string;
        tone?: string;
    }
    const facts = $derived(
        (
            [
                {
                    label: started ? "Started" : "Queued",
                    text: `${formatDayMonth(run.startedAt)} ${formatClockTime(run.startedAt)}`,
                    sub: `${formatRelativeCompact(run.startedAt, now)} ago`,
                    title: formatFullDateTime(run.startedAt),
                },
                // A short run ends when it starts; Ended would just repeat it.
                run.finishedAt &&
                    run.duration >= 60_000 && {
                        label: "Ended",
                        text: `${formatDayMonth(run.finishedAt)} ${formatClockTime(run.finishedAt)}`,
                        title: formatFullDateTime(run.finishedAt),
                    },
                waitedMs >= 1000 && {
                    label: "Waited",
                    text: formatDuration(waitedMs),
                    title: "Time between being queued and starting",
                },
                run.trigger === "service" && run.instance
                    ? { label: "Instance", text: String(run.instance + 1) }
                    : { label: "Trigger", text: triggerLabel(run) },
                run.retryAttempt && {
                    label: "Retry",
                    text: `${run.retryAttempt}${retryOf ? ` of ${retryOf}` : ""}`,
                    title: "Started again because an earlier run failed",
                    href: retryHref ?? undefined,
                },
                run.runBy && { label: "Run by", text: run.runBy },
                // A run cancelled before it started has its panel say who.
                run.stoppedBy && started && { label: "Stopped by", text: run.stoppedBy },
                { label: "Runner", text: run.runnerId, href: runnerHref ?? undefined },
                pid && { label: "PID", text: String(pid) },
                active &&
                    timeoutMs && {
                        label: "Limit",
                        text: formatDuration(timeoutMs),
                        title: "The task's time limit",
                    },
                (active || slow) &&
                    usualMs && {
                        label: "Usually",
                        text: formatDuration(usualMs),
                        title: "Median of the task's recent successful runs",
                        tone:
                            slow || (active && slowerThanUsual(clockMs, usualMs))
                                ? "text-warning-soft-text"
                                : undefined,
                    },
                run.peakMemoryBytes && {
                    label: "Memory",
                    text: formatBytes(run.peakMemoryBytes),
                    sub: "peak",
                    title: "Highest memory use of the run's processes",
                },
                run.cpuTimeMs && {
                    label: "CPU",
                    text: formatDuration(run.cpuTimeMs),
                    title: "CPU time used",
                },
            ] as (Fact | false | null | undefined | 0 | "")[]
        ).filter((f): f is Fact => !!f),
    );
</script>

<div
    class="run-line border-outline-faint shrink-0 space-y-3 border-b px-4 pt-3 pb-2.5 md:px-6"
    style={tone.wash ? `--rw-oc: ${tone.wash}` : undefined}
>
    <div class="flex flex-wrap items-center gap-x-4 gap-y-2">
        <h1
            class="flex min-w-0 flex-1 basis-full flex-wrap items-baseline gap-x-2 font-sans text-[17px] leading-tight sm:basis-auto"
        >
            <Icon
                size={16}
                strokeWidth={2.5}
                class="shrink-0 self-center {tone.icon} {story.busy
                    ? 'animate-spin [animation-duration:2.5s]'
                    : ''}"
                aria-hidden="true"
            />
            <span class="font-semibold {tone.text}">{story.headline}</span>
            {#if story.clock}
                <span class="text-on-surface font-mono text-[15px] font-medium tabular-nums"
                    >{formatDuration(clockMs)}</span
                >
            {/if}
            {#if exitCode != null}
                <span class="font-mono text-[15px] font-medium tabular-nums">
                    <span class="text-on-surface-faint" aria-hidden="true">·</span>
                    <span class="text-danger">exit {exitCode}</span>
                </span>
            {/if}
        </h1>
        <!-- Wraps on a phone rather than pushing the page sideways. -->
        <div class="flex min-w-0 flex-wrap items-center gap-2">
            {@render nav?.()}
            {@render actions?.()}
        </div>
    </div>

    <div class="flex flex-wrap items-end gap-x-6 gap-y-2">
        <dl class="flex min-w-0 flex-1 basis-full flex-wrap gap-x-6 gap-y-2 sm:basis-auto">
            {#each facts as fact (fact.label)}
                <div class="min-w-0" title={fact.title}>
                    <dt
                        class="text-on-surface-faint text-[10px] font-medium tracking-wider uppercase"
                    >
                        {fact.label}
                    </dt>
                    <dd class="m-0 text-[13px] whitespace-nowrap tabular-nums">
                        {#if fact.href}
                            <a
                                class="text-on-surface hover:text-primary underline-offset-2 hover:underline"
                                href={fact.href}>{fact.text}</a
                            >
                        {:else}
                            <span class={fact.tone ?? "text-on-surface"}>{fact.text}</span>
                        {/if}
                        {#if fact.sub}
                            <span class="text-on-surface-faint">{fact.sub}</span>
                        {/if}
                    </dd>
                </div>
            {/each}
        </dl>

        <!-- Tools sit left of the tabs so the tabs never shift when the
             tools come and go with the view. -->
        <div class="flex shrink-0 items-center gap-2">
            {@render tools?.()}
        </div>
        {#if views.length > 1}
            <!-- -mb: the tabs' underline sits on the header's bottom border. -->
            <div class="-mb-[11px] flex shrink-0 text-[13px] font-medium" role="tablist">
                {#each views as view (view.id)}
                    <button
                        type="button"
                        role="tab"
                        aria-selected={activeView === view.id}
                        class="cursor-pointer border-b-2 px-3 py-2 {activeView === view.id
                            ? 'border-primary text-on-surface'
                            : 'text-on-surface-muted hover:text-on-surface border-transparent'}"
                        onclick={() => (activeView = view.id)}>{view.label}</button
                    >
                {/each}
            </div>
        {/if}
    </div>
</div>

<style>
    /* Only a run that needs a look is washed in its outcome colour. */
    .run-line {
        --rw-oc: var(--color-surface-raised);
        background: color-mix(in srgb, var(--rw-oc) 7%, var(--color-surface-raised));
    }
</style>
