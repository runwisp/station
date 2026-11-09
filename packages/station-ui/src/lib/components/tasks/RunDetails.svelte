<!--
  The run's Details view: everything on record, IDs included, for the rare
  time it is needed (a support ticket, an API call), then its input values
  and its lifecycle timeline. The header keeps only what tells the run apart.
-->
<script lang="ts">
    import { Check, Copy } from "@lucide/svelte";
    import { CopyFeedback, formatBytes, formatDuration } from "@runwisp/ui";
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
    }: Props = $props();

    const copy = new CopyFeedback(1200);
    const started = $derived(run.hasStarted !== false);
    const inputEntries = $derived(Object.entries(inputs ?? {}));

    interface Row {
        label: string;
        value: string;
        /** A quieter second value after the first: a raw code, a unit. */
        note?: string;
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
            { label: "Status", value: status.label, tone: status.textColor, dot: status.dotColor },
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
            run.endReason && {
                label: "End reason",
                value: getEndReasonText(run.endReason),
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

    const card = "border-outline bg-surface-raised overflow-hidden rounded-md border shadow-sm";
    const cardTitle =
        "text-on-surface-muted border-outline border-b px-4 py-2.5 text-xs font-semibold tracking-wide uppercase";
</script>

