<script lang="ts">
    import { apiClient } from "#lib/api/client.js";
    import { errorMessage, unwrap, unwrapVoid } from "#lib/api/errors.js";
    import { ErrorState } from "@runwisp/ui";
    import { toast } from "@runwisp/ui/utils/toast.svelte.js";
    import { can, gotoForbidden } from "#lib/auth/permissions.js";
    import {
        ApiTokensPage,
        CursorPages,
        type ApiToken,
        type ApiTokenInput,
    } from "@runwisp/station-ui";
    import { untrack } from "svelte";
    import { LIST_DEFAULTS, fetchApiTokens } from "#lib/list-pages.js";
    import RequireOrg from "#lib/components/RequireOrg.svelte";
    import type { PageData } from "./$types";

    let { data }: { data: PageData } = $props();
    let user = $derived(data.user);

    let tokens = $state<ApiToken[]>([]);
    const pages = new CursorPages();
    let pageSize = $state(LIST_DEFAULTS.pageSize);
    // Only the newest load may write: a slow earlier page must not replace
    // the one on screen.
    let loadSeq = 0;
    // Fills the curl example with real ids, from the load.
    let tasks = $derived(data.tasks);
    // Hold the list until the first load so its "No …" empty state doesn't
    // flash, and so a failed first load shows an error instead of it.
    let loaded = $state(false);
    let loadError = $state<string | null>(null);
    // The page on screen, so the refetch effect below skips what the load
    // already brought.
    let shownKey = "";
    const keyOf = () => JSON.stringify([pages.after, pageSize]);

    // Adopt the load's first page before it renders.
    $effect.pre(() => {
        const { list, loadError: error } = data;
        untrack(() => {
            loadError = error;
            loaded = !!list;
            pages.reset();
            tokens = list?.tokens ?? [];
            if (list) pages.settle(list, list.tokens.length);
            shownKey = keyOf();
        });
    });

    async function loadTokens() {
        if (!user?.activeOrgId) return;
        const orgId = user.activeOrgId;
        const seq = ++loadSeq;
        try {
            const res = await fetchApiTokens(orgId, pageSize, pages.after);
            if (seq !== loadSeq) return;
            tokens = res.tokens;
            pages.settle(res, tokens.length);
            loaded = true;
            loadError = null;
        } catch (err) {
            if (loaded) toast.error(errorMessage(err, "Failed to load API tokens."));
            else loadError = errorMessage(err, "Failed to load API tokens.");
        }
    }

    $effect(() => {
        if (user?.activeOrgId && !can(user.permissions, "org.manage.tokens"))
            gotoForbidden("org.manage.tokens");
    });

    // A new page size starts over from the first page; the first run is
    // skipped so it doesn't drop the loaded page's cursor.
    let shownPageSize = LIST_DEFAULTS.pageSize;
    $effect(() => {
        if (pageSize === shownPageSize) return;
        shownPageSize = pageSize;
        untrack(() => pages.reset());
    });

    $effect(() => {
        const key = keyOf();
        if (!user?.activeOrgId || !can(user.permissions, "org.manage.tokens") || key === shownKey)
            return;
        shownKey = key;
        untrack(() => loadTokens());
    });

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
    {#if loadError}
        <div class="p-8">
            <ErrorState title="Couldn't load API tokens" message={loadError} onRetry={loadTokens} />
        </div>
    {:else if loaded}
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
