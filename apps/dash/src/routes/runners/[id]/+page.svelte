<script lang="ts">
    import { pageTitle } from "#lib/page-title.svelte.js";
    import {
        allowedBulkOps,
        can,
        canRunner,
        canSomeTasks,
        canTask,
    } from "#lib/auth/permissions.js";
    import EntityNotifications from "#lib/notifications/EntityNotifications.svelte";
    import { canReadAudit } from "#lib/audit.js";
    import RecentChanges from "#lib/components/RecentChanges.svelte";
    import { page } from "$app/state";
    import { apiClient } from "#lib/api/client.js";
    import { ApiError, errorMessage, toastError, unwrap, unwrapVoid } from "#lib/api/errors.js";
    import { liveRefresh } from "#lib/live-refresh.js";
    import { toast } from "@runwisp/ui/utils/toast.svelte.js";
    import { Alert, ErrorState, LinkButton } from "@runwisp/ui";
    import { toTaskRun } from "#lib/api/mappers.js";
    import { fetchRunnerDetail, type RunnerDetail } from "#lib/runner-detail.js";
    import { fetchRunHealth } from "#lib/api/run-health.js";
    import {
        CursorPages,
        RunnerDetailPage,
        type RunHealth,
        type RunnerTaskCounts,
        tokenExpiryDays,
        tokenExpiryLabel,
    } from "@runwisp/station-ui";
    import { dispatchTask } from "#lib/api/client.js";
    import { runBulk, runListParams, sameRunQuery, writeRunQuery } from "#lib/run-query.js";
    import { goto } from "$app/navigation";
    import { untrack } from "svelte";
    import type {
        Runner,
        RunnerConnection,
        RunnerLiveConnection,
        RunnerSystemStats,
        RunnerToken,
        RunnerTask,
        TaskRun,
        RunQuery,
        RunBulkOp,
    } from "@runwisp/station-ui";
    import type { PageData } from "./$types";

    let { data }: { data: PageData } = $props();
    let user = $derived(data.user);
    let perms = $derived(user?.permissions ?? []);
    let runnerId = $derived(page.params.id);
    // Checks on this runner, so a grant scoped to it counts.
    let canEdit = $derived(canRunner(perms, "runners.manage.edit", runnerId));
    // Runner variables reach every task on the runner, so saving them also
    // needs task edit there (the API checks the same).
    let canEditEnv = $derived(canEdit && canTask(perms, "tasks.manage.edit", undefined, runnerId));
    let canDelete = $derived(canRunner(perms, "runners.manage.delete", runnerId));
    let canRestart = $derived(canRunner(perms, "runners.manage.restart", runnerId));
    let canManageTokens = $derived(canRunner(perms, "runners.manage.tokens", runnerId));
    // Its tasks: the station narrows the list and refuses a task outside
    // the grants, as on the tasks list.
    let canRun = $derived(canSomeTasks(perms, "tasks.run.start"));
    let canReadTasks = $derived(canSomeTasks(perms, "tasks.read"));
    let canCreateTask = $derived(can(perms, "tasks.manage.create"));
    // Cancel waiting runs here while the runner is offline, among others.
    let bulkOps = $derived(allowedBulkOps((p) => canSomeTasks(perms, p)));

    let runner = $state<Runner | null>(null);
    $effect(() => {
        pageTitle.detail = runner?.id ?? "";
    });
    // Set when the first load fails, so the page explains instead of
    // "Loading runner…" forever.
    let loadError = $state<string | null>(null);
    let activeConnections = $state<RunnerConnection[]>([]);
    let liveConnections = $state<RunnerLiveConnection[]>([]);
    let activeTokens = $state<RunnerToken[]>([]);
    let activeTasks = $state<RunnerTask[]>([]);
    let taskCounts = $state<RunnerTaskCounts>();

    // The line under the header: how this runner's runs went lately.
    let health = $state<RunHealth | null>(null);
    async function loadHealth() {
        if (!user?.activeOrgId || !runnerId || !canReadTasks) return;
        const id = runnerId;
        // Services run for days and end on a stop: they say little about health.
        const h = await fetchRunHealth(user.activeOrgId, { runnerId: id, excludeServices: true });
        if (runnerId === id) health = h;
    }
    $effect(() => {
        void runnerId;
        untrack(() => {
            health = null;
            void loadHealth();
        });
    });
    const taskPages = new CursorPages();
    // One entry per live daemon, newest first.
    let daemonStats = $state<RunnerSystemStats[]>([]);

    let runs = $state<TaskRun[]>([]);
    const runPages = new CursorPages();
    let runsLoading = $state(false);
    // Seeded from the URL by the load, so a reload restores the view.
    let runsQuery = $derived<RunQuery>(data.runsQuery);
    // The task page and the runs query on screen, so the refetch effects
    // below skip what the load already brought.
    let tasksKey = "";
    let runsKey = "";
    const tasksKeyOf = () => JSON.stringify([runnerId, taskPages.after, taskPages.pageSize]);
    const runsKeyOf = () => JSON.stringify([runnerId, runsQuery, runPages.after]);

    function applyDetail(d: RunnerDetail) {
        activeConnections = d.activeConnections;
        liveConnections = d.liveConnections;
        daemonStats = d.daemonStats;
        activeTokens = d.activeTokens;
        activeTasks = d.activeTasks;
        if (d.tasksPage) taskPages.settle(d.tasksPage);
        taskCounts = d.taskCounts;
        runner = d.runner;
    }

    // Adopt each load (this runner, or another one the page navigated to)
    // before it renders; the page edits these copies from then on.
    $effect.pre(() => {
        const { detail, loadError: error, runsPage } = data;
        untrack(() => {
            loadError = error;
            taskPages.reset();
            runner = null;
            if (detail) applyDetail(detail);
            tasksKey = tasksKeyOf();
            runPages.restore(data.runsCursors);
            runs = runsPage?.runs ?? [];
            if (runsPage) runPages.settle(runsPage);
            // A list the load couldn't fetch is fetched (and explained) again.
            runsKey = runsPage ? runsKeyOf() : "";
        });
    });

    let refreshing = false;
    // Drops a response a newer load overtook, so a slow live refresh can't
    // put back what a Save, Disable or revoke just changed.
    let loadSeq = 0;
    // background: a quiet live refresh that keeps the page and skips the toast.
    async function loadData(background = false) {
        if (!user?.activeOrgId || !runnerId || (background && refreshing)) return;
        const orgId = user.activeOrgId;
        const seq = ++loadSeq;
        refreshing = true;
        try {
            const detail = await fetchRunnerDetail(orgId, runnerId, {
                canManageTokens,
                canReadTasks,
                tasksAfter: taskPages.after,
                tasksLimit: taskPages.pageSize,
            });
            if (seq !== loadSeq) return;
            applyDetail(detail);
            loadError = null;
        } catch (err) {
            if (seq !== loadSeq) return;
            if (!runner) loadError = errorMessage(err, "This runner couldn't be loaded.");
            else if (!background) toastError(err, "Couldn't refresh the runner.");
        } finally {
            refreshing = false;
        }
    }

    // Only the newest runs request lands: a live refresh with the old filter
    // mustn't overwrite the new one's rows or hide its spinner.
    let runsSeq = 0;
    async function handleRunsBulk(op: RunBulkOp, ids: string[]) {
        if (!user?.activeOrgId) return;
        await runBulk(user.activeOrgId, op, ids, () => loadRuns(true), runs);
    }

    async function loadRuns(background = false) {
        if (!user?.activeOrgId || !runnerId) return;
        const orgId = user.activeOrgId;
        const seq = ++runsSeq;
        if (!background) runsLoading = true;
        try {
            const res = unwrap(
                await apiClient.GET("/api/v1/orgs/{orgId}/runners/{runnerId}/runs", {
                    params: {
                        path: { orgId, runnerId },
                        query: runListParams(runsQuery, runPages.after),
                    },
                }),
            );
            if (seq !== runsSeq) return;
            runs = res.runs.map(toTaskRun);
            runPages.settle(res);
        } catch (err) {
            if (seq !== runsSeq) return;
            // A missing runner already gets the page-level error state.
            if (!background && !(err instanceof ApiError && err.status === 404)) {
                toastError(err, "Couldn't load runs.");
            }
        } finally {
            if (seq === runsSeq) runsLoading = false;
        }
    }

    // Refetch when the Task activity page changes. tasksKeyOf() reads the
    // cursor synchronously, which is what subscribes the effect.
    $effect(() => {
        const key = tasksKeyOf();
        if (!user?.activeOrgId || !runnerId || key === tasksKey) return;
        tasksKey = key;
        void loadData();
    });

    // Reload while the tab is visible, so the page flips between Online and
    // Offline on its own and the tasks, vitals and runs stay current. No stream
    // carries runner connects yet.
    const hasRunner = $derived(runner != null);
    $effect(() => {
        if (!hasRunner) return;
        return liveRefresh(() => Promise.all([loadData(true), loadRuns(true), loadHealth()]));
    });

    // The open tab lives in ?tab= so back from a run, or a reload, returns to it.
    function setTab(id: string) {
        const url = new URL(page.url.href);
        url.searchParams.set("tab", id);
        void goto(url, { replace: true, reset: false });
    }

    // Refetch the runs when the filter, sort or page changes. runsKeyOf()
    // reads them all synchronously, which is what subscribes the effect.
    $effect(() => {
        const key = runsKeyOf();
        // Not behind the error page: Retry brings the runner, then its runs.
        if (!user?.activeOrgId || !runner || key === runsKey) return;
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
    $effect(() => writeRunQuery(runsQuery, runPages.trail));

    function handleRunClick(run: TaskRun) {
        const taskId = (run as { taskId?: string }).taskId;
        if (taskId) {
            goto(`/tasks/${taskId}/runs/${run.id}?from=runner`);
        }
    }

    async function handleSave(updatedRunner: Runner) {
        if (!user?.activeOrgId) return;
        const orgId = user.activeOrgId;
        // Throw on a non-2xx so RunnerDetailPage's save flow reports the failure;
        // refetch only after a confirmed write so the UI never shows phantom edits.
        unwrapVoid(
            await apiClient.PATCH("/api/v1/orgs/{orgId}/runners/{runnerId}", {
                params: { path: { orgId, runnerId: updatedRunner.id } },
                // No `enabled`: the page's copy may be stale, and a save would
                // re-enable a runner someone disabled meanwhile.
                body: {
                    concurrencyLimit: updatedRunner.concurrencyLimit ?? undefined,
                    // An emptied limit is omitted above, which leaves it as is.
                    clear:
                        updatedRunner.concurrencyLimit == null ? ["concurrencyLimit"] : undefined,
                },
            }),
        );
        await loadData();
    }

    async function handleSaveEnv(env: Record<string, string>) {
        if (!user?.activeOrgId || !runnerId) return;
        try {
            unwrapVoid(
                await apiClient.PATCH("/api/v1/orgs/{orgId}/runners/{runnerId}", {
                    params: { path: { orgId: user.activeOrgId, runnerId } },
                    body: { env },
                }),
            );
        } catch (err) {
            toastError(err, "Couldn't save the runner variables.");
            return;
        }
        toast.success("Runner variables saved");
        await loadData();
    }

    async function handleCreateToken(expiresInDays: number) {
        if (!user?.activeOrgId || !runnerId) throw new Error("No context");
        const orgId = user.activeOrgId;

        let token: string;
        try {
            token = unwrap(
                await apiClient.POST("/api/v1/orgs/{orgId}/runners/{runnerId}/tokens", {
                    params: { path: { orgId, runnerId } },
                    body: { expiresInDays },
                }),
            ).token;
        } catch (err) {
            // Re-throw so the token dialog stays open on its config step.
            toastError(err, "Couldn't generate a token.");
            throw err;
        }
        await loadData();
        return token;
    }

    async function handleRevokeToken(hash: string) {
        if (!user?.activeOrgId || !runnerId) return;
        const orgId = user.activeOrgId;
        try {
            unwrapVoid(
                await apiClient.DELETE("/api/v1/orgs/{orgId}/runners/{runnerId}/tokens/{hash}", {
                    params: { path: { orgId, runnerId, hash } },
                }),
            );
        } catch (err) {
            // Re-throw so the revoke dialog stays open.
            toastError(err, "Couldn't revoke the token.");
            throw err;
        }
        await loadData();
    }

    async function handleRestartAgent() {
        if (!user?.activeOrgId || !runnerId) return;
        const orgId = user.activeOrgId;
        try {
            const res = unwrap(
                await apiClient.POST("/api/v1/orgs/{orgId}/runners/{runnerId}/restart", {
                    params: { path: { orgId, runnerId } },
                }),
            );
            if (res.delivered) {
                toast.success("Restart command sent to the daemon");
            } else if (res.reason) {
                toast.warning(`Couldn't restart: ${res.reason}.`);
            } else {
                toast.warning("The runner is offline, so there is no daemon to restart");
            }
        } catch (err) {
            toastError(err, "Couldn't restart the daemons.");
        }
    }

    async function handleToggle(enabled: boolean) {
        if (!user?.activeOrgId || !runnerId) return;
        const orgId = user.activeOrgId;
        const verb = enabled ? "enable" : "disable";
        try {
            unwrapVoid(
                await apiClient.PATCH("/api/v1/orgs/{orgId}/runners/{runnerId}", {
                    params: { path: { orgId, runnerId } },
                    body: { enabled },
                }),
            );
            toast.success(`Runner ${verb}d.`);
        } catch (err) {
            toastError(err, `Couldn't ${verb} the runner.`);
            return;
        }
        await loadData();
    }

    async function handleDelete(id: string) {
        if (!user?.activeOrgId) return;
        const orgId = user.activeOrgId;
        // Navigate only once the delete landed; a failure stays on this page.
        try {
            unwrapVoid(
                await apiClient.DELETE("/api/v1/orgs/{orgId}/runners/{runnerId}", {
                    params: { path: { orgId, runnerId: id } },
                }),
            );
        } catch (err) {
            toastError(err, `Couldn't delete runner ${id}.`);
            return;
        }
        toast.success(`Runner ${id} deleted.`);
        goto("/runners");
    }

    async function handleRunTask(task: RunnerTask) {
        if (!user?.activeOrgId || !runnerId) return;
        // Its page asks for the parameter values first.
        if (task.hasParams) return goto(`/tasks/${task.id}?run=1`);
        let runId: string;
        try {
            runId = await dispatchTask(user.activeOrgId, runnerId, task.id);
        } catch (err) {
            toastError(err, `Couldn't start ${task.displayName}.`);
            return;
        }
        goto(`/tasks/${task.id}/runs/${runId}?from=runner`);
    }

    function handleOpenTask(task: RunnerTask) {
        goto(`/tasks/${task.id}`);
    }
</script>

{#if runner}
    {@const expiryDays = tokenExpiryDays(runner.tokenExpiresAt, Date.now())}
    {#if expiryDays !== null}
        <Alert
            variant="warning"
            title="{tokenExpiryLabel(expiryDays)}: rotate it"
            class="m-4 mb-0 md:m-6 md:mb-0"
        >
            Create a new token under Manage runner tokens, put it in the daemon's config, then
            revoke the old one. Once it expires, the daemon can no longer connect.
        </Alert>
    {/if}
    <RunnerDetailPage
        {runner}
        stationUrl={user?.instance.publicUrl}
        {activeConnections}
        {liveConnections}
        {activeTasks}
        {taskPages}
        {taskCounts}
        {activeTokens}
        systemStats={daemonStats[0] ?? null}
        {daemonStats}
        {runs}
        {runPages}
        {runsLoading}
        runsInitialQuery={data.runsQuery}
        onRunsQueryChange={handleRunsQueryChange}
        onRunsBulk={bulkOps.length > 0 ? handleRunsBulk : undefined}
        runsBulkOps={bulkOps}
        onRunClick={handleRunClick}
        onSave={canEdit ? handleSave : undefined}
        onToggle={canEdit ? handleToggle : undefined}
        onSaveEnv={canEditEnv ? handleSaveEnv : undefined}
        initialTab={page.url.searchParams.get("tab") ?? undefined}
        onTabChange={setTab}
        onRestartAgent={canRestart ? handleRestartAgent : undefined}
        onCreateToken={canManageTokens ? handleCreateToken : undefined}
        onRevokeToken={canManageTokens ? handleRevokeToken : undefined}
        onDelete={canDelete ? handleDelete : undefined}
        onRunTask={canRun ? handleRunTask : undefined}
        onOpenTask={handleOpenTask}
        onNewTask={canCreateTask ? () => goto(`/tasks/new?runner=${runnerId}`) : undefined}
        notifications={can(user?.permissions ?? [], "notifications.read")
            ? notificationsTab
            : undefined}
        {health}
        changes={user?.activeOrgId && canReadAudit(user) ? changesTab : undefined}
    />
    {#snippet changesTab()}
        <RecentChanges orgId={user!.activeOrgId!} targetId={runner!.id} />
    {/snippet}
    {#snippet notificationsTab()}
        <EntityNotifications
            orgId={user!.activeOrgId!}
            kind="runner"
            id={runner!.id}
            noun="runner"
            canManage={can(user?.permissions ?? [], "notifications.manage.rules")}
        />
    {/snippet}
{:else if loadError}
    <div class="p-8">
        <ErrorState
            title="Couldn't open this runner"
            message={loadError}
            onRetry={() => loadData()}
        >
            {#snippet actions()}
                <LinkButton variant="ghost" href="/runners">Back to runners</LinkButton>
            {/snippet}
        </ErrorState>
    </div>
{/if}
