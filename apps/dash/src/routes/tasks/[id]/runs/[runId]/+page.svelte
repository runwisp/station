<script lang="ts">
    import LoadError from "#lib/components/LoadError.svelte";
    import { pageTitle } from "#lib/page-title.svelte.js";
    import { allowedServiceActions, canTask } from "#lib/auth/permissions.js";
    import { goto, refreshAll } from "$app/navigation";
    import { page } from "$app/state";
    import { bulkRuns, controlService, dispatchTask } from "#lib/api/client.js";
    import { liveRefresh } from "#lib/live-refresh.js";
    import { runBulk } from "#lib/run-query.js";
    import {
        fetchRunDetail,
        fetchRunEvents,
        fetchRunUsage,
        findInRunLog,
        loadRunNeighbours,
        stopRun,
    } from "#lib/run-detail.js";
    import { untrack } from "svelte";
    import { watchServiceStatus } from "#lib/service-status.js";
    import { toastError } from "#lib/api/errors.js";
    import type { FindQuery } from "@runwisp/ui";
    import { isTerminalExecStatus, taskRef } from "@runwisp/station-common";
    import {
        createRunLogStreaming,
        downloadArchive,
        streamFailureText,
    } from "#lib/log-streaming.js";
    import {
        MANUAL_TRIGGER_OFF,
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
    // Delete and Restore, as on the runs lists.
    let canDelete = $derived(allowed("tasks.run.delete"));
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
            if (runId === forId) eventsLoading = false;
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

    // The run's input values the task wouldn't use on its own: what a rerun
    // must send to run the same way. Sending any needs tasks.run.inputs.
    const chosenInputs = $derived.by(() => {
        const own = taskInfo?.inputValues ?? {};
        const diff = Object.entries(inputs ?? {}).filter(([k, v]) => own[k] !== v);
        return diff.length > 0 ? Object.fromEntries(diff) : null;
    });

    // Why a rerun can't start a run right now; the server would refuse it.
    // A disabled task still runs by hand, so disabling doesn't block it.
    const rerunBlocked = $derived(
        taskInfo?.trashed
            ? "The task is in the trash"
            : taskInfo?.manualTrigger === false
              ? MANUAL_TRIGGER_OFF
              : chosenInputs && !canChooseInputs
                ? "This run used input values you can't choose"
                : null,
    );

    // Promote a not-yet-running row the moment the daemon proves the run is
    // live (output arrives, or the `live` status frame) so the banner shows
    // "Running" instead of "Dispatching" until the task finishes.
    function promoteToRunning() {
        if (run && (run.status === "pending" || run.status === "dispatched")) {
            // hasStarted too, or the header keeps saying "Queued … ago".
            run = { ...run, status: "running", hasStarted: true };
        }
    }

    // After the stream closes terminal, the org DB row can still be a tick
    // behind the daemon's terminal event (statewriter write lag). Re-fetch
    // until the row reads terminal (bounded, mirroring the mount 404-grace
    // retry), so the banner never lands on a stale non-terminal status.
    async function refetchUntilTerminal() {
        const forId = runId;
        for (let attempt = 0; attempt < 12; attempt++) {
            await loadRun();
            if (runId !== forId) return; // navigated away
            if (run && isTerminalExecStatus(run.status)) return;
            await new Promise((r) => setTimeout(r, 250));
        }
    }

    // Each load (a new run, or Retry) starts the page's own state over:
    // the log, the banner and the timeline. Only the loaded run is tracked.
    $effect(() => {
        const exec = data.detail?.run;
        if (!exec) return;
        untrack(() => {
            const orgId = user?.activeOrgId;
            if (!orgId) return;
            resetLogs();
            streamedLineCount = 0;
            archiveFallbackDone = false;
            streamState = null;
            streamDetail = null;
            streamFailed = false;
            streamFailedReason = null;
            stopOutcome = null;
            events = [];
            void loadEvents();
            if (runNeverStarted(exec)) {
                // Never started: there is no log to load.
                archiveFallbackDone = true;
            } else if (isTerminalExecStatus(exec.status)) {
                archiveFallbackDone = true;
                void loadArchive(orgId, exec.runnerId, exec.id).catch(archiveFailed);
            } else {
                // Open the SSE stream even for pending/dispatched rows: the
                // server emits the waiting-for-daemon/dispatched status frames
                // so the banner can explain what we're waiting on.
                streamManager.start(orgId, exec.runnerId, exec.id);
            }
        });
        return () => streamManager.stop();
    });

    // The task's runs around this one (prev/next, "is this normal?"), from
    // the load, and again once the run ends here so a streak counts it.
    let neighbours = $derived(data.neighbours);
    const endedHere = $derived(
        !!run &&
            !!data.detail &&
            isTerminalExecStatus(run.status) &&
            !isTerminalExecStatus(data.detail.run.status),
    );
    $effect(() => {
        if (endedHere) untrack(() => void loadNeighbours());
    });
    async function loadNeighbours() {
        const orgId = user?.activeOrgId;
        const exec = run;
        if (!orgId || !exec || !taskId) return;
        const res = await loadRunNeighbours(orgId, taskId, exec).catch(() => null);
        if (runId === exec.id) neighbours = res;
    }

    // Keep the row fresh while the run is active or its end is a guess (lost
    // contact, unconfirmed stop): the stream misses steps and corrections.
    const watching = $derived(
        !!run &&
            (!isTerminalExecStatus(run.status) ||
                (run.status === "crashed" && run.endReason === "connection-lost") ||
                (run.status === "stopped" && run.endReason === "abandoned")),
    );
    $effect(() => {
        if (watching) return liveRefresh(refreshRun);
    });
    async function refreshRun() {
        const before = run;
        if (!before || !(await loadRun())) return;
        const after = run as TaskRun | null;
        if (!after || after.id !== before.id) return;
        if (after.status === before.status && after.endReason === before.endReason) return;
        void loadEvents();
        const orgId = user?.activeOrgId;
        if (!orgId || !isTerminalExecStatus(before.status) || runNeverStarted(after)) return;
        if (isTerminalExecStatus(after.status)) {
            // A guessed end the runner has since corrected: load the real log.
            void loadArchive(orgId, after.runnerId, after.id).catch(archiveFailed);
        } else {
            // A resumed run, terminal -> running again, has no archive yet:
            // follow it live, as if it had been running when the page opened.
            streamFailed = false;
            streamFailedReason = null;
            streamedLineCount = 0;
            archiveFallbackDone = false;
            streamManager.start(orgId, after.runnerId, after.id);
        }
    }

    // A service run: watch the service for its controls and current run.
    let serviceStatus = $state<ServiceStatus | null>(null);
    let refreshServiceStatus = $state<() => void>(() => {});
    const isServiceTask = $derived(taskInfo?.kind === "service");
    $effect(() => {
        const orgId = user?.activeOrgId;
        if (!isServiceTask || !orgId || !taskId) return;
        const watch = watchServiceStatus(orgId, taskId, (status, available) => {
            serviceStatus = available ? status : null;
        });
        refreshServiceStatus = watch.refresh;
        return watch.stop;
    });

    async function handleServiceControl(action: ServiceControlAction): Promise<boolean> {
        if (!user?.activeOrgId || !taskId) return false;
        const delivered = await controlService(user.activeOrgId, taskId, action);
        // The station stored the wish whether or not the runner took it.
        if (taskInfo)
            taskInfo = { ...taskInfo, desiredState: action === "stop" ? "stopped" : "running" };
        return delivered;
    }

    const service = $derived(
        isServiceTask && taskInfo && !taskInfo.trashed
            ? {
                  status: serviceStatus,
                  desiredState: taskInfo.desiredState,
                  enabled: taskInfo.enabled,
                  manualTrigger: taskInfo.manualTrigger,
                  onControl: handleServiceControl,
                  allowed: allowedServiceActions(allowed),
                  onRefresh: refreshServiceStatus,
              }
            : null,
    );

    async function handleStop() {
        if (!user?.activeOrgId || !run) return;
        try {
            stopOutcome = await stopRun(user.activeOrgId, run.runnerId, run.id);
        } catch (err) {
            toastError(err, "Couldn't stop the run.");
            return;
        }
        await Promise.all([loadRun(), loadEvents()]);
    }

    async function handleDownloadLogs() {
        if (!user?.activeOrgId || !run) return;
        await downloadArchive(user.activeOrgId, run.runnerId, run.id);
    }

    async function handleRestore() {
        if (!user?.activeOrgId || !run) return;
        await bulkRuns(user.activeOrgId, "restore", [run.id]);
        await loadRun();
    }

    // The runs list's delete for this one run: the same toast with Undo. The
    // page stays open on the run, now with its trash notice.
    async function handleDelete() {
        if (!user?.activeOrgId || !run) return;
        // runBulk has toasted a failure; it rethrows only for the lists' selection.
        await runBulk(user.activeOrgId, "delete", [run.id], loadRun).catch(() => {});
    }

    function handleFind(q: FindQuery) {
        if (!user?.activeOrgId || !run) return Promise.reject(new Error("no run"));
        return findInRunLog(user.activeOrgId, run.runnerId, run.id, q);
    }

    // Keeps ?from= so the breadcrumb stays put while stepping between runs.
    function runHref(id: string) {
        return `/tasks/${taskId}/runs/${id}${fromParam ? `?from=${fromParam}` : ""}`;
    }

    async function handleRerun() {
        if (!user?.activeOrgId || !run || !taskId) return;
        // Same input as this run, as the bulk rerun does.
        const runId = await dispatchTask(user.activeOrgId, run.runnerId, taskId, chosenInputs);
        // The $effect keyed on the runId param loads it.
        await goto(runHref(runId));
    }
</script>

{#if user && user.activeOrgId && run}
    <RunDetailPage
        bind:this={runDetailPage}
        {run}
        {taskName}
        taskHref="/tasks/{taskId}"
        from={fromParam}
        {inputs}
        {fetchLogs}
        {highlightLine}
        {events}
        {eventsLoading}
        fetchUsage={(id, since) => fetchRunUsage(user.activeOrgId!, run!.runnerId, id, since)}
        {streamState}
        {streamDetail}
        {streamFailed}
        {streamFailedReason}
        {stopOutcome}
        onRetryStream={handleRetryStream}
        onStop={canStop ? handleStop : undefined}
        onRerun={canStart ? handleRerun : undefined}
        {rerunBlocked}
        onDownloadLogs={handleDownloadLogs}
        onFindInLog={handleFind}
        onRestore={canDelete ? handleRestore : undefined}
        onDelete={canDelete ? handleDelete : undefined}
        timeoutMs={taskInfo?.timeoutMs}
        recentRuns={neighbours?.runs}
        recentComplete={neighbours?.complete}
        {service}
        {runHref}
        runnerHref="/runners/{run.runnerId}"
    />
{:else if data.loadError}
    <LoadError
        title="Couldn't open this run"
        message={data.loadError.message}
        notFoundTitle={data.loadError.notFound ? "This run doesn't exist" : undefined}
        onRetry={() => refreshAll()}
        back={{ href: `/tasks/${taskId}`, label: "Back to task" }}
    />
{/if}
