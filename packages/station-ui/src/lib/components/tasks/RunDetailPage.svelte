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

    // Busy until onRerun navigates to the new run, so a double click can't
    // start two.
    let rerunning = $state(false);
    async function handleRerunSafe() {
        if (rerunning || rerunBlocked) return;
        rerunning = true;
        try {
            await onRerun?.();
        } catch (err) {
            if (!alreadyReported(err))
                toast.error(extractErrorMessage(err, "Couldn't start a new run"));
        } finally {
            rerunning = false;
        }
    }

    const canRerun = $derived(story.rerun && !!onRerun);
    const canStopRun = $derived(!!story.stop && !!onStop && !isServiceRun);
    const canDownload = $derived(isTerminal && !!run.hasStoredLog && !!onDownloadLogs);

    // Stopping can't be undone, so it asks first.
    let stopConfirmOpen = $state(false);
    function askStop() {
        stopConfirmOpen = true;
    }

    async function handleDownloadSafe() {
        try {
            await onDownloadLogs?.();
        } catch (err) {
            if (!alreadyReported(err))
                toast.error(extractErrorMessage(err, "Couldn't download the log"));
        }
    }

    let restoring = $state(false);
    async function handleRestore() {
        restoring = true;
        try {
            await onRestore?.();
        } catch (err) {
            if (!alreadyReported(err))
                toast.error(extractErrorMessage(err, "Couldn't restore the run"));
        } finally {
            restoring = false;
        }
    }

    // A running instance's process, from the service's snapshot.
    const pid = $derived(
        isServiceRun && !isTerminal
            ? service?.status?.instances.find((i) => i.runId === run.id)?.pid
            : null,
    );

    // A finished instance run: the daemon has started the instance again,
    // so point to the run it is on now (when the snapshot names exactly one).
    const currentRunId = $derived.by(() => {
        if (!isServiceRun || !isTerminal || run.instance == null || !service?.status) return null;
        const same = service.status.instances.filter((i) => i.index === run.instance);
        const id = same.length === 1 ? same[0].runId : undefined;
        return id && id !== run.id ? id : null;
    });
    // A failed instance run of a crash-looping service says so: one failure
    // is noise, a loop is the problem.
    const crashLoop = $derived(
        isServiceRun && story.tone === "danger" && service?.status
            ? serviceCrashLoop(service.status)
            : null,
    );

    let consoleWrap = $state(false);
    let activeView = $state<RunView>("output");
    const views = $derived<{ id: RunView; label: string }[]>([
        { id: "output", label: story.body === "console" ? "Output" : "Status" },
        { id: "details", label: "Details" },
    ]);

    // Find in log, over the console. findLine steers the console's highlight.
    // Search reads the stored log, which an unreachable one isn't.
    const canFind = $derived(!!onFindInLog && story.body === "console" && !streamFailed);
    let findOpen = $state(false);
    let findLine = $state<number | null>(null);
    function closeFind() {
        findOpen = false;
        findLine = null;
    }

    function onWindowKey(e: KeyboardEvent) {
        if (e.defaultPrevented || e.altKey || isTypingTarget(e.target)) return;
        const mod = e.ctrlKey || e.metaKey;
        if (canFind && activeView === "output" && (e.key === "/" || (mod && e.key === "f"))) {
            e.preventDefault();
            findOpen = true;
        }
    }

    // The last line the console received, for the failure strip to quote.
    const tail = new RunTail();
    let lastLine = $state<string | null>(null);
    function noteTail(result: Awaited<ReturnType<FetchLogsFn>>) {
        tail.note(result);
        lastLine = tail.last;
    }
    const tailedFetchLogs = $derived<FetchLogsFn | undefined>(
        fetchLogs &&
            (async (from, to) => {
                const result = await fetchLogs(from, to);
                noteTail(result);
                return result;
            }),
    );

    export function onStream(event: LogEvent) {
        noteTail(event);
        logConsole?.onStream(event);
    }

    export function reset() {
        tail.reset();
        lastLine = null;
        closeFind();
        logConsole?.reset();
    }
</script>

<svelte:window onkeydown={onWindowKey} />

<!-- page-fill: the console reaches the window's right edge, so <main>
     drops its reserved scrollbar gutter here. -->
<PageContainer variant="flush" class="page-fill">
    <RunLine
        {run}
        {story}
        {clockMs}
        now={clock.now}
        {timeoutMs}
        usualMs={context.usualMs}
        {retryHref}
        {retryOf}
        {views}
        bind:activeView
        {runnerHref}
        {pid}
    >
        {#snippet nav()}
            <RunTrail
                {run}
                {taskName}
                {tasksHref}
                {taskHref}
                {from}
                prev={context.prev}
                next={context.next}
                {runHref}
            />
        {/snippet}
        {#snippet tools()}
            <RunTools
                console={activeView === "output" && story.body === "console"}
                onToggleFind={canFind
                    ? () => (findOpen ? closeFind() : (findOpen = true))
                    : undefined}
                {findOpen}
                bind:wrap={consoleWrap}
                onDownload={canDownload ? handleDownloadSafe : undefined}
            />
        {/snippet}
        {#snippet actions()}
            <RunActions
                {story}
                {isServiceRun}
                {service}
                {taskName}
                canStop={!!story.stop && !!onStop}
                {canRerun}
                {rerunning}
                {rerunBlocked}
                onStop={askStop}
                onRerun={handleRerunSafe}
            />
        {/snippet}
    </RunLine>

    <RunNotices
        {run}
        now={clock.now}
        onRestore={onRestore ? handleRestore : undefined}
        {restoring}
        currentHref={currentRunId && runHref ? runHref(currentRunId) : null}
        crashRestarts={crashLoop?.restarts}
    />
    <!-- A state panel says it all itself; the strip would repeat it. -->
    {#if story.body === "console" && !(currentRunId && runHref)}
        <RunStatusBanner
            {run}
            {story}
            {streamState}
            {streamDetail}
            {streamFailed}
            {streamFailedReason}
            {stopOutcome}
            {onRetryStream}
            {lastLine}
            streak={context.streak}
            newer={context.newer && runHref
                ? { label: context.newer.label, href: runHref(context.newer.run.id) }
                : null}
        />
    {/if}

    <!-- Output: the console, or the state panel of a run with no log. The
         console stays mounted (hidden) behind the other views and under a
         waiting run's panel: it holds the live stream and its scroll. -->
    <div
        class={[
            "bg-term relative flex min-h-[20rem] flex-1 flex-col",
            story.body === "console" && "pt-2",
            activeView !== "output" && "hidden",
        ]}
    >
        {#if story.body !== "never-ran"}
            {#key run.id}
                <LogConsole
                    bind:this={logConsole}
                    bind:wrap={consoleWrap}
                    startAtTop={isTerminal}
                    fetchLogs={tailedFetchLogs}
                    highlightLine={findLine ?? highlightLine}
                    unavailable={streamFailed}
                    class="min-h-0 flex-1"
                />
            {/key}
        {/if}
        {#if story.body !== "console"}
            <div class={story.body === "waiting" ? "absolute inset-0 flex" : "flex flex-1"}>
                <RunStatePanel
                    {story}
                    runnerId={run.runnerId}
                    {runnerHref}
                    onCancel={canStopRun ? askStop : undefined}
                    onRerun={canRerun ? handleRerunSafe : undefined}
                    {rerunning}
                    {rerunBlocked}
                    onTimeline={() => (activeView = "details")}
                    note={context.streak}
                />
            </div>
        {/if}
        {#if findOpen && canFind && onFindInLog}
            <RunLogFind
                search={onFindInLog}
                onJump={(line) => (findLine = line)}
                onClose={closeFind}
            />
        {/if}
    </div>

    <!-- Details scrolls in its own pane: a page scrollbar would shift the
         header (and its tabs) sideways on switching views. -->
    {#if activeView === "details"}
        <div class="min-h-0 flex-1 overflow-y-auto">
            <RunDetails
                {run}
                {taskName}
                {taskHref}
                {runnerHref}
                {retryHref}
                {retryOf}
                {inputs}
                {events}
                {eventsLoading}
            />
        </div>
    {/if}
</PageContainer>

<AlertDialog
    bind:open={stopConfirmOpen}
    title={isServiceRun ? "Restart this run?" : (story.stop?.confirmTitle ?? "Stop this run?")}
    description={isServiceRun
        ? "This run stops and the runner starts it again as a new run. Output so far is kept."
        : story.stop?.confirmText}
    confirmLabel={isServiceRun ? "Restart" : (story.stop?.confirmLabel ?? "Stop")}
    cancelLabel={story.stop?.label === "Cancel" ? "Keep it queued" : undefined}
    onConfirm={() => onStop?.()}
/>
