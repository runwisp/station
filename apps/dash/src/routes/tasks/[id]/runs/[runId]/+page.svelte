<script lang="ts">
    import { pageTitle } from "#lib/page-title.svelte.js";
    import { allowedServiceActions, canTask } from "#lib/auth/permissions.js";
    import { goto, refreshAll } from "$app/navigation";
    import { page } from "$app/state";
    import { bulkRuns, controlService, dispatchTask } from "#lib/api/client.js";
    import { liveRefresh } from "#lib/live-refresh.js";
    import {
        fetchRunDetail,
        fetchRunEvents,
        findInRunLog,
        loadRunNeighbours,
        stopRun,
    } from "#lib/run-detail.js";
    import { untrack } from "svelte";
    import { watchServiceStatus } from "#lib/service-status.js";
    import { toastError } from "#lib/api/errors.js";
    import { ErrorState, LinkButton } from "@runwisp/ui";
    import { isTerminalExecStatus, taskRef } from "@runwisp/station-common";
    import {
        createRunLogStreaming,
        downloadArchive,
        streamFailureText,
    } from "#lib/log-streaming.js";
    import {
        RunDetailPage,
        runNeverStarted,
        runTitleMark,
        type TaskRun,
        type RunEvent,
        type StreamStatusState,
        type ServiceStatus,
        type ServiceControlAction,
    } from "@runwisp/station-ui";
    import type { PageData } from "./$types";

    let { data }: { data: PageData } = $props();
    let user = $derived(data.user);
    let perms = $derived(user?.permissions ?? []);
    // Checks on this run's task, so a grant scoped to it or its runner counts.
    let allowed = $derived((p: string) => canTask(perms, p, taskId, run?.runnerId));
    let canStart = $derived(allowed("tasks.run.start"));
    let canStop = $derived(allowed("tasks.run.stop"));
    let canChooseInputs = $derived(allowed("tasks.run.inputs"));
    let canRestore = $derived(allowed("tasks.run.delete"));
    let taskId = $derived(page.params.id);
    let runId = $derived(page.params.runId);
    // Optional ?line=N deep-link from the log-search panel: scroll the console
    // to that absolute line and highlight it. NaN (absent/garbage) → no target.
    let highlightLine = $derived.by(() => {
        const raw = page.url.searchParams.get("line");
        if (raw === null) return null;
        const n = Number(raw);
        return Number.isFinite(n) ? n : null;
    });

    // ?from=runs|runner: the list this run was opened from, for the breadcrumb.
    let fromParam = $derived.by(() => {
        const f = page.url.searchParams.get("from");
        return f === "runs" || f === "runner" ? (f as "runs" | "runner") : null;
    });

    // The load brings the run and its task; the page overrides them as the
    // run moves on (refetches, live output), until the next navigation.
    let run = $derived(data.detail?.run ?? null);
    let inputs = $derived(data.detail?.inputs ?? null);
    let taskName = $derived(data.taskName);
    // The run's task, for a service run's controls.
    let taskInfo = $derived(data.taskInfo);
    // The tab title leads with the run's state, so a background tab says
    // when the run is done.
    $effect(() => {
        pageTitle.detail =
            run && taskName
                ? `${runTitleMark(run)} ${run.taskCounter ? `#${run.taskCounter} ` : ""}${taskRef(run.runnerId, taskName)}`
                : "";
    });
    let runDetailPage: ReturnType<typeof RunDetailPage> | undefined = $state();

    // Lifecycle timeline (events endpoint) + live SSE stream state for the
    // status banner. No polling: timeline refetches on load, on the terminal
    // status frame, and after a stop action.
    let events = $state<RunEvent[]>([]);
    let eventsLoading = $state(false);
    let streamState = $state<StreamStatusState | null>(null);
    let streamDetail = $state<string | null>(null);
    let streamFailed = $state(false);
    let streamFailedReason = $state<string | null>(null);
    let stopOutcome = $state<"stopping" | "noop" | null>(null);

    // Lines received over the live stream, and whether the archive has been
    // (or is being) loaded. When the stream ends without delivering anything
    // (the page raced a just-finished run and the server's already-terminal
    // guard returned an empty final frame, say), fall back to the archived log instead of leaving the console empty.
    let streamedLineCount = 0;
    let archiveFallbackDone = false;

    const {
        manager: streamManager,
        fetchLogs,
        loadArchive,
        reset: resetLogs,
    } = createRunLogStreaming({
        onData(frame) {
            streamedLineCount += frame.lineCount;
            // Live output proves the run is executing: surface "Running"
            // even if the row is still pending/dispatched in our last fetch.
            promoteToRunning();
        },
        onNewLines(slice) {
            runDetailPage?.onStream(slice);
        },
        onStatus(frame) {
            // A status frame means the transport is healthy again; clear any
            // prior failure so the banner stops showing "live output
            // unavailable" once we reconnect.
            streamFailed = false;
            streamFailedReason = null;
            streamState = frame.state;
            streamDetail = frame.detail ?? null;
            // The server reports `live` only after the daemon starts sending,
            // so a stuck pending/dispatched row in the UI can be promoted.
            if (frame.state === "live") {
                promoteToRunning();
            }
            // Refetch when the run goes terminal so the row + timeline pick up
            // the final status/endReason without any polling. The org DB write
            // can lag the terminal event, so retry until the row reads terminal.
            if (frame.state === "terminal") {
                void refetchUntilTerminal();
                void loadEvents();
            }
        },
        onStreamFailed(info) {
            streamFailed = true;
            streamFailedReason = streamFailureText(info.lastState);
        },
        onFinished() {
            void Promise.all([refetchUntilTerminal(), loadEvents()]).then(() => {
                const orgId = user?.activeOrgId;
                const exec = run;
                if (!orgId || !exec) return;
                if (
                    streamedLineCount === 0 &&
                    !archiveFallbackDone &&
                    isTerminalExecStatus(exec.status) &&
                    !runNeverStarted(exec)
                ) {
                    archiveFallbackDone = true;
                    void loadArchive(orgId, exec.runnerId, exec.id).catch(archiveFailed);
                }
            });
        },
        isStillActive: () => !!run && !isTerminalExecStatus(run.status),
    });

    // A finished run's log failed to load from storage or the runner: show the
    // banner with Retry instead of leaving an empty console with no reason.
    function archiveFailed(err: unknown) {
        console.error("Failed to load archived logs", err);
        streamFailed = true;
        streamFailedReason ??= "The log couldn't be loaded.";
    }

    function handleRetryStream() {
        streamFailed = false;
        streamFailedReason = null;
        // A terminal run never opened the stream: its logs came from storage
        // or the runner, so retry that load instead.
        const orgId = user?.activeOrgId;
        if (!streamManager.retry() && orgId && run) {
            void loadArchive(orgId, run.runnerId, run.id).catch(archiveFailed);
        }
    }

    async function loadEvents() {
        if (!user?.activeOrgId || !runId || !run) return;
        const orgId = user.activeOrgId;
        const runnerId = run.runnerId;
        const forId = runId;
        eventsLoading = events.length === 0;
        try {
            const res = await fetchRunEvents(orgId, runnerId, forId);
            if (runId !== forId) return; // navigated to another run meanwhile
            events = res;
        } catch (err) {
            console.error("Failed to load run timeline", err);
        } finally {
            eventsLoading = false;
        }
    }

    // Refetches the run on screen; false when that failed.
    async function loadRun(): Promise<boolean> {
        if (!user?.activeOrgId || !runId || !taskId) return false;
        const forId = runId;
        try {
            const res = await fetchRunDetail(user.activeOrgId, taskId, forId);
            // A late answer for the run we just left (a terminal refetch still
            // looping when Rerun navigated) must not overwrite the new one.
            if (runId !== forId) return true;
            run = res.run;
            inputs = res.inputs;
            return true;
        } catch (err) {
            console.error("Failed to refresh the run", err);
            return false;
        }
    }

