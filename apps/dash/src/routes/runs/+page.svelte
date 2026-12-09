<script lang="ts">
    import { allowedBulkOps, canSomeTasks } from "#lib/auth/permissions.js";
    import { goto } from "$app/navigation";
    import { errorMessage, toastError } from "#lib/api/errors.js";
    import { liveRefresh } from "#lib/live-refresh.js";
    import { runBulk, sameRunQuery, writeRunQuery } from "#lib/run-query.js";
    import { fetchRunList, searchRunnerOptions, searchTaskOptions } from "#lib/list-pages.js";
    import { untrack } from "svelte";
    import RequireOrg from "#lib/components/RequireOrg.svelte";
    import {
        CursorPages,
        RunsPage,
        type RunBulkOp,
        type RunQuery,
        type TaskRun,
    } from "@runwisp/station-ui";
    import { ErrorState } from "@runwisp/ui";
    import type { PageData } from "./$types";

    let { data }: { data: PageData } = $props();
    let user = $derived(data.user);
    let bulkOps = $derived(allowedBulkOps((p) => canSomeTasks(user?.permissions ?? [], p)));

    let runs = $state<TaskRun[]>([]);
    const pages = new CursorPages();
    let loading = $state(true);
    // A failed first load must not fall through to "No runs yet"; later
    // reloads (filter changes) keep the table and only toast.
    let loaded = false;
    let loadError = $state<string | null>(null);
    // Seeded from the URL by the load, so a shared/reloaded link restores
    // the exact view.
    let query = $derived<RunQuery>(data.query);
    // The query of the rows on screen, so the refetch effect below skips
    // what the load already brought.
    let shownKey = "";
    const keyOf = () => JSON.stringify([query, pages.after]);

    // Adopt the load's first page before it renders.
    $effect.pre(() => {
        const { list, loadError: error } = data;
        untrack(() => {
            loadError = error;
            loaded = !!list;
            loading = false;
            pages.restore(data.cursors);
            runs = list?.runs ?? [];
            if (list) pages.settle(list, list.runs.length);
            shownKey = keyOf();
        });
    });

    // The filter pickers search on the station.
    const searchTasks = (q: string) =>
        user?.activeOrgId ? searchTaskOptions(user.activeOrgId, q) : Promise.resolve([]);
    const searchRunners = (q: string) =>
        user?.activeOrgId ? searchRunnerOptions(user.activeOrgId, q) : Promise.resolve([]);

    // background: a quiet refetch (live refresh) that keeps the rows on
    // screen and only reports a failure while nothing has loaded yet. Only the
    // newest request lands, so a slow refetch can't undo a filter change.
    let loadSeq = 0;
    async function loadRuns(background = false) {
        if (!user?.activeOrgId) return;
        const orgId = user.activeOrgId;
        const seq = ++loadSeq;
        if (!background) loading = true;
        try {
            const res = await fetchRunList(orgId, query, pages.after);
            if (seq !== loadSeq) return;
            runs = res.runs;
            pages.settle(res, runs.length);
            loaded = true;
            loadError = null;
        } catch (err) {
            if (seq !== loadSeq) return;
            if (!loaded) loadError = errorMessage(err, "Failed to load runs.");
            else if (!background) toastError(err, "Failed to load runs.");
        } finally {
            if (seq === loadSeq) loading = false;
        }
    }

    // Refetch when the filter, sort or page changes. keyOf() reads them all
    // synchronously, which is what subscribes the effect.
    $effect(() => {
        const key = keyOf();
        if (!user?.activeOrgId || key === shownKey) return;
        shownKey = key;
        void loadRuns();
    });

    // Runs change status on their own; keep the page current while it's open.
    $effect(() => {
        if (user?.activeOrgId) return liveRefresh(() => loadRuns(true));
    });

    function handleQueryChange(q: RunQuery) {
        if (sameRunQuery(q, query)) return;
        query = q;
        pages.reset();
    }
    // The filter, sort and page live in the URL, so back from a run or a
    // reload returns to them.
    $effect(() => writeRunQuery(query, pages.trail));

    function handleRowClick(run: TaskRun) {
        if (run.taskId) goto(`/tasks/${run.taskId}/runs/${run.id}?from=runs`);
    }

    async function handleBulk(op: RunBulkOp, ids: string[]) {
        if (!user?.activeOrgId) return;
        await runBulk(user.activeOrgId, op, ids, () => loadRuns(true), runs);
    }
</script>

<RequireOrg {user}>
    {#if loadError}
        <div class="p-8">
            <ErrorState title="Couldn't load runs" message={loadError} onRetry={() => loadRuns()} />
        </div>
    {:else}
        <RunsPage
            {runs}
            {pages}
            {loading}
            {searchTasks}
            {searchRunners}
            initialQuery={data.query}
            onQueryChange={handleQueryChange}
            onRowClick={handleRowClick}
            onBulk={bulkOps.length > 0 ? handleBulk : undefined}
            {bulkOps}
        />
    {/if}
</RequireOrg>
