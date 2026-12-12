<script lang="ts">
    import { allowedBulkOps, canSomeTasks } from "#lib/auth/permissions.js";
    import { goto } from "$app/navigation";
    import { liveRefresh } from "#lib/live-refresh.js";
    import { runBulk, sameRunQuery, writeRunQuery } from "#lib/run-query.js";
    import { fetchRunList, searchRunnerOptions, searchTaskOptions } from "#lib/list-pages.js";
    import { untrack } from "svelte";
    import { PagedList } from "#lib/paged-list.svelte.js";
    import RequireOrg from "#lib/components/RequireOrg.svelte";
    import { RunsPage, type RunBulkOp, type RunQuery, type TaskRun } from "@runwisp/station-ui";
    import { ErrorState } from "@runwisp/ui";
    import type { PageData } from "./$types";

    let { data }: { data: PageData } = $props();
    let user = $derived(data.user);
    let bulkOps = $derived(allowedBulkOps((p) => canSomeTasks(user?.permissions ?? [], p)));

    // Seeded from the URL by the load, so a shared/reloaded link restores
    // the exact view.
    let query = $derived<RunQuery>(data.query);
    const list = new PagedList(
        (after) => (user?.activeOrgId ? fetchRunList(user.activeOrgId, query, after) : undefined),
        () => query,
        (p) => p.runs,
        "Failed to load runs.",
    );
    let runs = $derived(list.page?.runs ?? []);
    const pages = list.pages;

    // Adopt the load's first page before it renders.
    $effect.pre(() => {
        const { list: page, loadError, cursors } = data;
        untrack(() => list.adopt(page, loadError, cursors));
    });

    // The filter pickers search on the station.
    const searchTasks = (q: string) =>
        user?.activeOrgId ? searchTaskOptions(user.activeOrgId, q) : Promise.resolve([]);
    const searchRunners = (q: string) =>
        user?.activeOrgId ? searchRunnerOptions(user.activeOrgId, q) : Promise.resolve([]);

    // Refetch when the filter, sort or page changes.
    $effect(() => list.refetch(!!user?.activeOrgId));

    // Runs change status on their own; keep the page current while it's open.
    $effect(() => {
        if (user?.activeOrgId) return liveRefresh(() => list.load(true));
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
        await runBulk(user.activeOrgId, op, ids, () => list.load(true), runs);
    }
</script>

<RequireOrg {user}>
    {#if list.error}
        <div class="p-8">
            <ErrorState
                title="Couldn't load runs"
                message={list.error}
                onRetry={() => list.load()}
            />
        </div>
    {:else}
        <RunsPage
            {runs}
            {pages}
            loading={list.loading}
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
