<script lang="ts">
    import { AlertDialog, PageContainer, LogConsole, TickingNow } from "@runwisp/ui";
    import { isTypingTarget } from "@runwisp/ui/utils/typing-target.js";
    import { alreadyReported, isTerminalExecStatus, runNumber } from "@runwisp/station-common";
    import type {
        TaskRun,
        RunEvent,
        RunView,
        LogFindResult,
        ServiceStatus,
        ServiceControlAction,
        ServiceDesiredState,
    } from "./types.js";
    import type { StreamStatusState } from "./stream-state.js";
    import type { FetchLogsFn, LogEvent } from "@runwisp/ui/log-console/types.js";
    import { toast } from "@runwisp/ui/utils/toast.svelte.js";
    import { extractErrorMessage } from "@runwisp/ui/utils/error.js";
    import { serviceCrashLoop } from "./status-display.js";
    import { runStory } from "./run-story.js";
    import { runContext } from "./run-context.js";
    import RunLine from "./RunLine.svelte";
    import RunTrail from "./RunTrail.svelte";
    import RunTools from "./RunTools.svelte";
    import RunNotices from "./RunNotices.svelte";
    import RunStatusBanner from "./RunStatusBanner.svelte";
    import RunStatePanel from "./RunStatePanel.svelte";
    import RunLogFind from "./RunLogFind.svelte";
    import { RunTail } from "./run-tail.js";
    import RunDetails from "./RunDetails.svelte";
    import RunActions from "./RunActions.svelte";

    interface Props {
        run: TaskRun;
        taskName: string;
        tasksHref?: string;
        taskHref?: string;
        /** The list the run was opened from, for the breadcrumb (?from=). */
        from?: "runs" | "runner" | null;
        /** The run's input values. */
        inputs?: Record<string, string> | null;
        fetchLogs?: FetchLogsFn;
        /** Absolute log line to scroll to and highlight (log-search deep-link). */
        highlightLine?: number | null;
        /** Lifecycle timeline rows from the events endpoint. */
        events?: RunEvent[];
        eventsLoading?: boolean;
        /** Last SSE `status` frame state from the log stream. */
        streamState?: StreamStatusState | null;
        streamDetail?: string | null;
        /** The live stream gave up, or the log couldn't be loaded. */
        streamFailed?: boolean;
        streamFailedReason?: string | null;
        /** Outcome of the most recent Stop action. */
        stopOutcome?: "stopping" | "noop" | null;
        /** Reconnect the live log stream without rebuilding the page. */
        onRetryStream?: () => void;
        onStop?: () => Promise<void>;
        onRerun?: () => Promise<void>;
        /** Why Rerun can't start a run now (task disabled or in the trash). */
        rerunBlocked?: string | null;
        /** Saves the archived log; offered once the run is terminal. */
        onDownloadLogs?: () => Promise<void>;
        /** Finds matching lines in this run's log. */
        onFindInLog?: (query: string) => Promise<LogFindResult>;
        /** Takes a trashed run out of the trash. */
        onRestore?: () => Promise<void>;
        /** The task's time limit in ms. */
        timeoutMs?: number | null;
        /** The task's latest runs, for prev/next and "is this normal?". */
        recentRuns?: TaskRun[];
        /** recentRuns reaches back to the task's first run. */
        recentComplete?: boolean;
        /**
         * The service this run is an instance run of. Its controls join the
         * header, and a finished run points to the instance's current one.
         */
        service?: {
            /** Latest supervisor snapshot, or null when none is on hand. */
            status: ServiceStatus | null;
            desiredState?: ServiceDesiredState;
            enabled: boolean;
            /** Omit for viewers who can't manage the service. */
            onControl?: (action: ServiceControlAction) => Promise<boolean>;
            /** The actions the viewer may fire; all by default. */
            allowed?: ServiceControlAction[];
            onRefresh?: () => void;
        } | null;
        /** Another run's page. */
        runHref?: (runId: string) => string;
        /** The run's runner page. */
        runnerHref?: string;
    }

    let {
        run,
        taskName,
        tasksHref = "/tasks",
        taskHref,
        from = null,
        inputs = null,
        fetchLogs,
        highlightLine = null,
        events = [],
        eventsLoading = false,
        streamState = null,
        streamDetail = null,
        streamFailed = false,
        streamFailedReason = null,
        stopOutcome = null,
        onRetryStream,
        onStop,
        onRerun,
        rerunBlocked = null,
        onDownloadLogs,
        onFindInLog,
        onRestore,
        timeoutMs = null,
        recentRuns = [],
        recentComplete = false,
        service = null,
        runHref,
        runnerHref,
    }: Props = $props();

    let logConsole: { onStream: (event: LogEvent) => void; reset: () => void } | null =
        $state(null);

    const isTerminal = $derived(isTerminalExecStatus(run.status));
    // A service's instance run: the daemon starts the instance again whenever
    // its run ends, so Rerun never applies and stopping it is a restart.
    const isServiceRun = $derived(run.trigger === "service");

    // The runner's message for a rejected run rides its terminal event.
    const terminalDetail = $derived.by(() => {
        const ev = events.findLast((e) => e.kind === "terminal");
        try {
            const d = ev?.detail ? (JSON.parse(ev.detail) as { detail?: string }) : null;
            return d?.detail ?? null;
        } catch {
            return null;
        }
    });
    const story = $derived(
        runStory(run, { timeoutMs, detail: terminalDetail, service: isServiceRun }),
    );
    const context = $derived(runContext(run, recentRuns, recentComplete, isServiceRun));
    const retryHref = $derived(run.retryOfRunId && runHref ? runHref(run.retryOfRunId) : null);
    const retryOf = $derived.by(() => {
        const r = run.retryOfRunId && recentRuns.find((x) => x.id === run.retryOfRunId);
        return r ? runNumber(r) : null;
    });

    // A 1s clock so the headline's time counts up live while it is running
    // or waiting; reading clock.now inside a derived subscribes it to the tick.
    const clock = new TickingNow(1000);
    $effect(() => clock.start());
    const clockMs = $derived.by(() => {
        const now = clock.now.getTime();
        if (story.clock === "wait")
            return Math.max(0, now - (run.createdAt ?? run.startedAt).getTime());
        if (isTerminal) return run.duration;
        return Math.max(run.duration, now - run.startedAt.getTime());
    });

