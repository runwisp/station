<script lang="ts">
    import { pageTitle } from "#lib/page-title.svelte.js";
    import { taskRef } from "@runwisp/station-common";
    import { allowedBulkOps, allowedServiceActions, can, canTask } from "#lib/auth/permissions.js";
    import { goto } from "$app/navigation";
    import { page } from "$app/state";
    import { dispatchTask, controlService, clearTaskOverrides } from "#lib/api/client.js";
    import { watchServiceStatus } from "#lib/service-status.js";
    import { ApiError, errorMessage, toastError } from "#lib/api/errors.js";
    import { fetchTaskDetail, fetchTaskRuns, searchTaskTargets } from "#lib/task-detail.js";
    import { manyAsked, TaskCopiesState } from "#lib/task-copies.svelte.js";
    import { untilListed } from "#lib/start-runs.js";
    import {
        deleteTask,
        saveTask,
        saveTriggers,
        saveTriggersOnRunners,
        setEnabledOnRunners,
        setTaskEnabled,
    } from "#lib/task-edit.js";
    import { fetchRunHealth } from "#lib/api/run-health.js";
    import { liveRefresh } from "#lib/live-refresh.js";
    import { ErrorState, LinkButton } from "@runwisp/ui";
    import { toTaskRun } from "#lib/api/mappers.js";
    import { isLongRunningTask, isTerminalExecStatus } from "@runwisp/station-common";
    import { createRunLogStreaming } from "#lib/log-streaming.js";
    import {
        CursorPages,
        TaskDetailPage,
        type Task,
        type TaskRunner,
        type TaskRun,
        type TaskSchedule,
        type TaskTrigger,
        type RunQuery,
        type RunBulkOp,
        type RunHealth,
        type ServiceStatus,
        type ServiceControlAction,
    } from "@runwisp/station-ui";
    import { runBulk, runListParams, sameRunQuery, writeRunQuery } from "#lib/run-query.js";
    import { untrack } from "svelte";
    import type { PageData } from "./$types";
    import EntityNotifications from "#lib/notifications/EntityNotifications.svelte";
    import { canReadAudit } from "#lib/audit.js";
    import RecentChanges from "#lib/components/RecentChanges.svelte";

    let { data }: { data: PageData } = $props();
    let user = $derived(data.user);
    let perms = $derived(user?.permissions ?? []);
    // Checks on this task, so a grant scoped to it or its runner counts.
    let allowed = $derived((p: string) => canTask(perms, p, task?.id, task?.runnerId));
    let canCreate = $derived(can(perms, "tasks.manage.create"));
    let canChooseInputs = $derived(allowed("tasks.run.inputs"));
    let bulkOps = $derived(allowedBulkOps(allowed));
    let canReadRunners = $derived(can(user?.permissions ?? [], "runners.read"));
    let canReadNotifications = $derived(can(user?.permissions ?? [], "notifications.read"));
    let canManageRules = $derived(can(user?.permissions ?? [], "notifications.manage.rules"));
    let taskId = $derived(page.params.id);
    let task = $state<Task | null>(null);
    // The task on each of its runners. ?runners= picks the ones the page
    // acts on (all when absent); the copy on screen is the first of them.
    const taskCopies = new TaskCopiesState(
        () => user?.activeOrgId,
        () => taskId,
    );
    let copies = $derived(taskCopies.value);
    let runnersParam = $derived(page.url.searchParams.get("runners"));
    let picked = $derived(taskCopies.picked(runnersParam, task?.runnerId));
    // Several runners picked: the runs are theirs, and Run now, the menu and
    // the editors act on each.
    let showAll = $derived(picked.length > 1);
    function pick(runnerIds: string[]) {
        const url = task && taskCopies.pickUrl(new URL(page.url.href), runnerIds, task.id);
        if (url) void goto(url, { replace: true, reset: false });
    }
    // A link picking runners without the copy in its path moves to one of theirs.
    $effect(() => {
        if (copies && task && !picked.includes(task.runnerId)) untrack(() => pick(picked));
    });
    // An edit needs every picked copy, as it applies to each; a run or a
    // delete acts on the copies that allow it.
    const may = (p: string, every = false) =>
        showAll ? taskCopies.may(perms, p, picked, every) : allowed(p);
    let canEdit = $derived(may("tasks.manage.edit", true));
    let canDelete = $derived(may("tasks.manage.delete"));
    let canStart = $derived(may("tasks.run.start"));
    let pickedCopies = $derived(copies?.copies.filter((c) => picked.includes(c.runnerId)) ?? []);
    let runnerScope = $derived(
        taskCopies.scope(
            picked,
            pick,
            canCreate ? () => goto(`/tasks/new?from=${taskId}&add=1`) : undefined,
        ),
    );
    // Triggers save at once to the picked runners, so they must agree there.
    let triggersDiffer = $derived(taskCopies.triggersDiffer(picked));
    // The copies the Notifications and Changes tabs cover.
    let shownCopies = $derived(
        showAll ? pickedCopies : task ? [{ id: task.id, runnerId: task.runnerId }] : [],
    );

    // The open tab lives in ?tab= so back from a run, or a reload, returns to it.
    function setTab(id: string) {
        const url = new URL(page.url.href);
        url.searchParams.set("tab", id);
        void goto(url, { replace: true, reset: false });
    }
    $effect(() => {
        pageTitle.detail = task
            ? showAll
                ? task.displayName
                : taskRef(task.runnerId, task.displayName)
            : "";
    });
    // Run now on a list sends a task with parameters here (?run=1) to ask for
    // their values; start that flow once and drop the flag.
    $effect(() => {
        if (!taskDetailPage || !page.url.searchParams.has("run")) return;
        untrack(() => {
            if (canStart) taskDetailPage!.requestRunNow();
            const url = new URL(page.url.href);
            url.searchParams.delete("run");
            void goto(url, { replace: true, reset: false });
        });
    });
    // Set when the first load fails, so the page shows why instead of
    // "Loading task…" forever (bad link, deleted task, no access).
    let loadError = $state<string | null>(null);
    let runners = $state<TaskRunner[]>([]);
    let schedules = $state<TaskSchedule[]>([]);
    let triggers = $state<TaskTrigger[]>([]);
    let triggerTargets = $state<{ id: string; name: string }[]>([]);
    let runs = $state<TaskRun[]>([]);
    const runPages = new CursorPages();
    let runsLoading = $state(false);
    let taskDetailPage = $state<ReturnType<typeof TaskDetailPage> | undefined>();

    let serviceStatus = $state<ServiceStatus | null>(null);
    let serviceStatusAvailable = $state(false);
    const isService = $derived(task?.kind === "service");

    // Over the runs: how the picked runners' runs went lately.
    let health = $state<RunHealth | null>(null);
    const healthKey = $derived(shownCopies.map((c) => c.id).join(","));
    async function loadHealth() {
        if (!user?.activeOrgId || !healthKey || isService) return;
        const key = healthKey;
        const h = await fetchRunHealth(user.activeOrgId, { taskId: key.split(",") });
        if (healthKey === key) health = h;
    }
    $effect(() => {
        void healthKey;
        untrack(() => {
            health = null;
            void loadHealth();
        });
    });

    // Seeded from the URL by the load, so a shared/reloaded link restores
    // the exact view.
    let runsQuery = $derived<RunQuery>(data.runsQuery);
    // The query and cursor of the runs on screen, so the refetch effect
    // below skips what the load already brought.
    let runsKey = "";
    // Bumped per runs request (and per task adopted); only the newest lands.
    let runsSeq = 0;
    // With several runners picked, they decide the list, so their arrival
    // (or a new pick) loads it.
    const runsKeyOf = (runners = showAll ? picked : null) =>
        JSON.stringify([taskId, runsQuery, runPages.after, runners]);

    // Adopt each load (this task, or another one the page navigated to)
    // before it renders; the page edits these copies from then on.
    $effect.pre(() => {
        const { detail, loadError: error, runsPage } = data;
        untrack(() => {
            loadError = error;
            task = detail?.task ?? null;
            schedules = detail?.schedules ?? [];
            triggers = detail?.triggers ?? [];
            runners = detail?.runners ?? [];
            runPages.restore(data.runsCursors);
            runsSeq++; // drop the previous task's runs still in flight
            runs = runsPage?.runs ?? [];
            if (runsPage) runPages.settle(runsPage);
            // A list the load couldn't fetch is fetched (and explained) again;
            // the load fetches this copy's runs alone.
            runsKey = runsPage ? runsKeyOf(null) : "";
        });
    });

    const isLongRunning = $derived(isLongRunningTask(task?.restartPolicy, task?.concurrencyLimit));

    const liveRun = $derived(
        isLongRunning && !showAll
            ? (runs.find(
                  (e) =>
                      e.status === "running" || e.status === "pending" || e.status === "stopping",
              ) ?? null)
            : null,
    );

    const { manager: liveStreamManager, fetchLogs: liveFetchLogs } = createRunLogStreaming({
        onNewLines(slice) {
            taskDetailPage?.onStream(slice);
        },
        onReset() {
            taskDetailPage?.reset();
        },
        onFinished() {
            void loadRuns();
        },
        isStillActive: () => !!liveRun && !isTerminalExecStatus(liveRun.status),
    });

    $effect(() => {
        const exec = liveRun;
        const orgId = user?.activeOrgId;
        if (exec && orgId && !isTerminalExecStatus(exec.status)) {
            liveStreamManager.start(orgId, exec.runnerId, exec.id);
        } else {
            liveStreamManager.stop();
        }
        return () => liveStreamManager.stop();
    });

    // Reloads the task after an edit, or after a failed load (Retry).
    // keepSchedules: the server's schedules didn't change, so keep the bound
    // copy and the user's unsaved edits in it.
    async function loadTask(keepSchedules = false) {
        if (!user?.activeOrgId || !taskId) return;
        const id = taskId;
        try {
            const res = await fetchTaskDetail(user.activeOrgId, id, canReadRunners);
            // Navigated to another task meanwhile: this one isn't on screen.
            if (taskId !== id) return;
            task = res.task;
            if (!keepSchedules) schedules = res.schedules;
            triggers = res.triggers;
            runners = res.runners;
            loadError = null;
        } catch (err) {
            if (taskId !== id) return;
            if (task) toastError(err, "Failed to refresh the task.");
            else loadError = errorMessage(err, "This task couldn't be loaded.");
        }
    }

    // The trigger picker searches the org's tasks on the station, one short
    // page per query; only the newest answer lands.
    let targetSeq = 0;
    async function searchTriggerTargets(q: string) {
        if (!user?.activeOrgId || !task) return;
        const orgId = user.activeOrgId;
        const self = task.id;
        const seq = ++targetSeq;
        try {
            const found = await searchTaskTargets(orgId, q, self);
            if (seq === targetSeq) triggerTargets = found;
        } catch (err) {
            console.error("Failed to search tasks", err);
        }
    }

    // A quiet refresh of what changes on its own: runner presence and the last
    // run. It leaves the task form and schedules alone, so edits survive.
    async function refreshLive() {
        if (!user?.activeOrgId || !task) return;
        const orgId = user.activeOrgId;
        const id = task.id;
        try {
            const res = await fetchTaskDetail(orgId, id, canReadRunners);
            // Navigated to another task meanwhile: don't paint this one's
            // runner and last run onto it.
            if (task?.id !== id) return;
            runners = res.runners;
            task.lastRunAt = res.task.lastRunAt;
            task.lastRunStatus = res.task.lastRunStatus;
            task.lastRunId = res.task.lastRunId;
        } catch (err) {
            console.error("Failed to refresh the task", err);
        }
    }

    // background: a quiet refetch (live refresh) that keeps the rows and
    // stays silent on failure. Only the newest request lands, so a slow
    // refetch can't undo a filter change.
    async function loadRuns(background = false) {
        if (!user?.activeOrgId || !taskId) return;
        const orgId = user.activeOrgId;
        const seq = ++runsSeq;
        if (!background) runsLoading = true;
        try {
            const res = await fetchTaskRuns(
                orgId,
                taskId,
                showAll ? pickedCopies.map((c) => c.id) : null,
                runListParams(runsQuery, runPages.after),
            );
            if (seq !== runsSeq) return;
            runs = res.runs.map(toTaskRun);
            runPages.settle(res);
        } catch (err) {
            // A missing task already gets the page-level error state.
            if (
                !background &&
                seq === runsSeq &&
                !(err instanceof ApiError && err.status === 404)
            ) {
                toastError(err, "Failed to load runs.");
            }
        } finally {
            if (seq === runsSeq) runsLoading = false;
        }
    }

    // Runs change status on their own; keep the Runs tab and the header's
    // runner and last-run state current while the page is open.
    $effect(() => {
        if (!user?.activeOrgId || !taskId) return;
        return liveRefresh(() => Promise.all([loadRuns(true), refreshLive(), loadHealth()]));
    });

    async function handleServiceControl(action: ServiceControlAction): Promise<boolean> {
        if (!user?.activeOrgId || !taskId) return false;
        const delivered = await controlService(user.activeOrgId, taskId, action);
        // The station stored the intent whether or not the runner took it;
        // mirror it so the "Manually stopped" badge and Stop button follow.
        if (task) task.desiredState = action === "stop" ? "stopped" : "running";
        return delivered;
    }

    // Reset overridden fields (empty = all) to their runwisp.toml value; the
    // server applies it at once, so reload to show the TOML values.
    async function handleClearOverrides(fields: string[]): Promise<void> {
        if (!user?.activeOrgId || !taskId) return;
        const resetsSchedules = (
            fields.length > 0 ? fields : (task?.overriddenFields ?? [])
        ).includes("schedules");
        await clearTaskOverrides(user.activeOrgId, taskId, fields);
        await loadTask(!resetsSchedules);
    }

    // Watch the service snapshot while viewing a service; torn down on
    // navigate-away or kind change.
    let refreshServiceStatus = $state<() => void>(() => {});
    $effect(() => {
        if (!isService || !user?.activeOrgId || !taskId) return;
        const watch = watchServiceStatus(user.activeOrgId, taskId, (status, available) => {
            serviceStatus = status;
            serviceStatusAvailable = available;
        });
        refreshServiceStatus = watch.refresh;
        return watch.stop;
    });

    // Refetch the runs when the filter, sort or page changes. runsKeyOf()
    // reads them all synchronously, which is what subscribes the effect.
    $effect(() => {
        const key = runsKeyOf();
        // Not behind the error page: Retry brings the task, then its runs.
        // A link picking several runners waits for the copies, so it doesn't
        // flash one runner's runs.
        if (!user?.activeOrgId || !task || key === runsKey || (manyAsked(runnersParam) && !copies))
            return;
        runsKey = key;
        void loadRuns();
    });

    function handleRunsQueryChange(query: RunQuery) {
        if (sameRunQuery(query, runsQuery)) return;
        runsQuery = query;
        runPages.reset();
    }
    // The runs filter, sort and page live in the URL, so back from a run or a
    // reload returns to them.
    $effect(() => writeRunQuery(runsQuery, runPages.trail, { runners: runnersParam ?? "" }));

    // Refetch after: delete/restore move rows across the live/deleted
    // filter, so whichever one is showing is the list that needs a refresh.
    async function handleRunsBulk(op: RunBulkOp, ids: string[]) {
        if (!user?.activeOrgId) return;
        await runBulk(user.activeOrgId, op, ids, () => loadRuns(true), runs);
    }

    // Each write reloads the copies too: the picker and the drafts read them.
    async function handleSave(updatedTask: Task & { taskSchedules: TaskSchedule[] }) {
        if (!user?.activeOrgId || !task) return;
        await saveTask(user.activeOrgId, task.id, updatedTask);
        await Promise.all([loadTask(), taskCopies.load()]);
    }

    async function handleSaveRunners(runnerIds: string[]) {
        if (!user?.activeOrgId || !task) return;
        try {
            await taskCopies.save(user.activeOrgId, task.id, runnerIds);
        } finally {
            await loadTask();
        }
    }

    async function handleSetEnabled(enabled: boolean) {
        if (!user?.activeOrgId || !task) return;
        if (showAll) await setEnabledOnRunners(user.activeOrgId, task.id, picked, enabled);
        else await setTaskEnabled(user.activeOrgId, task.id, enabled);
        await Promise.all([loadTask(true), taskCopies.load()]);
    }

    async function handleTriggersChange(next: TaskTrigger[]) {
        if (!user?.activeOrgId || !task) return;
        if (showAll) await saveTriggersOnRunners(user.activeOrgId, task.id, picked, next);
        else triggers = await saveTriggers(user.activeOrgId, task.id, next);
        await Promise.all([showAll && loadTask(true), taskCopies.load()]);
    }

    async function handleRunNow(t: Task, inputValues?: Record<string, string>) {
        const orgId = user?.activeOrgId;
        if (!orgId) return;
        if (showAll) {
            const ids = await taskCopies.startRuns(
                orgId,
                perms,
                picked,
                t.displayName,
                inputValues,
            );
            return untilListed(
                ids,
                () => loadRuns(true),
                () => runs,
            );
        }
        const runId = await dispatchTask(orgId, t.runnerId, t.id, inputValues);
        await goto(`/tasks/${t.id}/runs/${runId}`); // keeps Run now busy until it opens
    }

    // The task stays on the runners not picked (and on a runwisp.toml copy),
    // so the page moves to one of them.
    async function handleDelete(id: string) {
        if (!user?.activeOrgId) return;
        if (showAll) await taskCopies.delete(user.activeOrgId, perms, picked);
        else await deleteTask(user.activeOrgId, id);
        const left = copies?.copies.find(
            (c) => !picked.includes(c.runnerId) || c.source === "toml",
        );
        goto(left ? `/tasks/${left.id}` : "/tasks");
    }
</script>

{#if user && user.activeOrgId && task}
    <TaskDetailPage
        bind:this={taskDetailPage}
        initialTab={page.url.searchParams.get("tab") ?? undefined}
        onTabChange={setTab}
        {task}
        {runners}
        {runs}
        {runPages}
        {runsLoading}
        runsInitialQuery={data.runsQuery}
        onRunsQueryChange={handleRunsQueryChange}
        onRunsBulk={bulkOps.length > 0 ? handleRunsBulk : undefined}
        runsBulkOps={bulkOps}
        bind:schedules
        onSave={canEdit ? handleSave : undefined}
        onSaveRunners={canEdit ? handleSaveRunners : undefined}
        onRunNow={canStart ? handleRunNow : undefined}
        {canChooseInputs}
        onDelete={canDelete ? handleDelete : undefined}
        onDuplicate={canCreate ? () => goto(`/tasks/new?from=${taskId}`) : undefined}
        onRunClick={(exec) => goto(`/tasks/${exec.taskId ?? taskId}/runs/${exec.id}`)}
        {liveRun}
        {liveFetchLogs}
        {serviceStatus}
        {serviceStatusAvailable}
        runHref={(runId: string) => `/tasks/${taskId}/runs/${runId}`}
        onServiceControl={showAll ? undefined : handleServiceControl}
        serviceControlActions={allowedServiceActions(allowed)}
        onRefreshServiceStatus={refreshServiceStatus}
        onClearOverrides={canEdit && !showAll ? handleClearOverrides : undefined}
        onSetEnabled={canEdit ? handleSetEnabled : undefined}
        {triggers}
        {triggerTargets}
        onSearchTriggerTargets={searchTriggerTargets}
        onTriggersChange={canEdit && !triggersDiffer ? handleTriggersChange : undefined}
        notifications={canReadNotifications ? notificationsTab : undefined}
        {health}
        changes={canReadAudit(user) ? changesTab : undefined}
        {runnerScope}
    />
    {#snippet changesTab()}
        <RecentChanges orgId={user!.activeOrgId!} targets={shownCopies} />
    {/snippet}
    {#snippet notificationsTab()}
        <EntityNotifications
            orgId={user!.activeOrgId!}
            kind="task"
            copies={shownCopies}
            name={task!.name}
            noun={task!.kind === "service" ? "service" : "task"}
            canManage={canManageRules}
        />
    {/snippet}
{:else if loadError}
    <div class="p-8">
        <ErrorState title="Couldn't open this task" message={loadError} onRetry={() => loadTask()}>
            {#snippet actions()}
                <LinkButton variant="ghost" href="/tasks">Back to tasks</LinkButton>
            {/snippet}
        </ErrorState>
    </div>
{/if}
