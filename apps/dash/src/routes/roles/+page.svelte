<script lang="ts">
    import { goto } from "$app/navigation";
    import { apiClient } from "#lib/api/client.js";
    import { unwrapVoid } from "#lib/api/errors.js";
    import { ErrorState } from "@runwisp/ui";
    import { can, gotoForbidden } from "#lib/auth/permissions.js";
    import { RolesListPage, type Role } from "@runwisp/station-ui";
    import type { TableQuery } from "@runwisp/ui";
    import { untrack } from "svelte";
    import { sameTableQuery, writeTableQuery } from "#lib/table-state.js";
    import { LIST_DEFAULTS, fetchRoleList } from "#lib/list-pages.js";
    import { PagedList } from "#lib/paged-list.svelte.js";
    import RequireOrg from "#lib/components/RequireOrg.svelte";
    import type { PageData } from "./$types";

    let { data }: { data: PageData } = $props();
    let user = $derived(data.user);

    // Seeded from the URL by the load, so a shared/reloaded link restores
    // the exact view.
    let query = $derived<TableQuery>(data.query);
    let allowed = $derived(!!user?.activeOrgId && can(user.permissions, "org.manage.roles"));
    const list = new PagedList(
        (after) => (allowed ? fetchRoleList(user!.activeOrgId!, query, after) : undefined),
        () => query,
        (p) => p.roles,
        "Failed to load roles.",
    );
    let roles = $derived(list.page?.roles ?? []);
    let userRoleIds = $derived(list.page?.userRoleIds ?? []);
    const pages = list.pages;
    const loadData = () => list.load();

    // Adopt the load's first page before it renders.
    $effect.pre(() => {
        const { list: page, loadError, cursors } = data;
        untrack(() => list.adopt(page, loadError, cursors));
    });

    function handleQueryChange(q: TableQuery) {
        if (sameTableQuery(q, query, LIST_DEFAULTS)) return;
        query = q;
        pages.reset();
    }
    // The filter and page live in the URL, so back from a role or a reload
    // returns to them.
    $effect(() => writeTableQuery(query, LIST_DEFAULTS, { after: pages.trail }));

    $effect(() => {
        if (user?.activeOrgId && !allowed) gotoForbidden("org.manage.roles");
    });
    // Load the page on screen when the filter or page changes. A short wait
    // folds a burst of keystrokes in the search box into one request.
    $effect(() => list.refetch(allowed, 150));

    function handleNavigateCreate() {
        goto("/roles/create");
    }

    function handleNavigateEdit(role: Role) {
        goto(`/roles/${role.id}`);
    }

    async function handleDeleteRoles(ids: string[]) {
        if (!user?.activeOrgId) return;
        const orgId = user.activeOrgId;
        // unwrapVoid so any failed delete rejects and RolesListPage reports
        // it instead of toasting a false success (matches the members list).
        // Reload even when one delete fails: the others went through and must
        // disappear from the list. The rejection still reaches the page's toast.
        try {
            await Promise.all(
                ids.map(async (roleId) =>
                    unwrapVoid(
                        await apiClient.DELETE("/api/v1/orgs/{orgId}/roles/{roleId}", {
                            params: { path: { orgId, roleId } },
                        }),
                    ),
                ),
            );
        } finally {
            await loadData();
        }
    }
</script>

<RequireOrg {user}>
    {#if list.error}
        <div class="p-8">
            <ErrorState title="Couldn't load roles" message={list.error} onRetry={loadData} />
        </div>
    {:else if list.loaded}
        <RolesListPage
            {roles}
            {pages}
            {userRoleIds}
            userPermissions={user!.permissions}
            licensed={user!.instance.grants.includes("custom_roles")}
            onCreate={handleNavigateCreate}
            onEdit={handleNavigateEdit}
            onDelete={handleDeleteRoles}
            initialQuery={data.query}
            onQueryChange={handleQueryChange}
        />
    {/if}
</RequireOrg>
