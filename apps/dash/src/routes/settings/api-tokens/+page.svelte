<script lang="ts">
    import { apiClient } from "#lib/api/client.js";
    import { unwrap, unwrapVoid } from "#lib/api/errors.js";
    import { ErrorState } from "@runwisp/ui";
    import { can, gotoForbidden } from "#lib/auth/permissions.js";
    import { ApiTokensPage, type ApiTokenInput } from "@runwisp/station-ui";
    import { untrack } from "svelte";
    import { LIST_DEFAULTS, fetchApiTokens } from "#lib/list-pages.js";
    import { PagedList } from "#lib/paged-list.svelte.js";
    import { writeTableQuery } from "#lib/table-state.js";
    import RequireOrg from "#lib/components/RequireOrg.svelte";
    import type { PageData } from "./$types";

    let { data }: { data: PageData } = $props();
    let user = $derived(data.user);

    let pageSize = $state(LIST_DEFAULTS.pageSize);
    // Fills the curl example with real ids, from the load.
    let tasks = $derived(data.tasks);
    let allowed = $derived(!!user?.activeOrgId && can(user.permissions, "org.manage.tokens"));
    const list = new PagedList(
        (after) => (allowed ? fetchApiTokens(user!.activeOrgId!, pageSize, after) : undefined),
        () => pageSize,
        (p) => p.tokens,
        "Failed to load API tokens.",
    );
    let tokens = $derived(list.page?.tokens ?? []);
    const pages = list.pages;
    const loadTokens = () => list.load();

    // Adopt the load's first page before it renders.
    $effect.pre(() => {
        const { list: page, loadError, cursors } = data;
        untrack(() => list.adopt(page, loadError, cursors));
    });

    $effect(() => {
        if (user?.activeOrgId && !allowed) gotoForbidden("org.manage.tokens");
    });

    // A new page size starts over from the first page; the first run is
    // skipped so it doesn't drop the loaded page's cursor.
    let shownPageSize = LIST_DEFAULTS.pageSize;
    $effect(() => {
        if (pageSize === shownPageSize) return;
        shownPageSize = pageSize;
        untrack(() => pages.reset());
    });

    // The page lives in the URL, so a reload returns to it. The page size
    // isn't written: a reload starts from the one last picked anyway.
    $effect(() =>
        writeTableQuery({ values: {}, page: 1, pageSize: LIST_DEFAULTS.pageSize }, LIST_DEFAULTS, {
            after: pages.trail,
        }),
    );

    $effect(() => list.refetch(allowed));

    async function handleCreate(input: ApiTokenInput): Promise<string> {
        const orgId = user!.activeOrgId!;
        const res = unwrap(
            await apiClient.POST("/api/v1/orgs/{orgId}/api-tokens", {
                params: { path: { orgId } },
                body: input,
            }),
        );
        // The new token heads the first page.
        pages.reset();
        await loadTokens();
        return res.token;
    }

    async function handleRevoke(id: string) {
        const orgId = user!.activeOrgId!;
        unwrapVoid(
            await apiClient.DELETE("/api/v1/orgs/{orgId}/api-tokens/{tokenId}", {
                params: { path: { orgId, tokenId: id } },
            }),
        );
        await loadTokens();
    }
</script>

<RequireOrg {user}>
    {#if list.error}
        <div class="p-8">
            <ErrorState
                title="Couldn't load API tokens"
                message={list.error}
                onRetry={loadTokens}
            />
        </div>
    {:else if list.loaded}
        <ApiTokensPage
            {tokens}
            {pages}
            bind:pageSize
            orgId={user!.activeOrgId!}
            userPermissions={user!.permissions}
            onCreate={handleCreate}
            onRevoke={handleRevoke}
            {tasks}
        />
    {/if}
</RequireOrg>
