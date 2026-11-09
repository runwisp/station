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

