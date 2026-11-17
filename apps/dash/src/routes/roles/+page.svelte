<script lang="ts">
    import { goto } from "$app/navigation";
    import { apiClient } from "#lib/api/client.js";
    import { errorMessage, unwrapVoid } from "#lib/api/errors.js";
    import { ErrorState } from "@runwisp/ui";
    import { toast } from "@runwisp/ui/utils/toast.svelte.js";
    import { can, gotoForbidden } from "#lib/auth/permissions.js";
    import { CursorPages, RolesListPage, type Role } from "@runwisp/station-ui";
    import type { TableQuery } from "@runwisp/ui";
    import { untrack } from "svelte";
    import { sameTableQuery, writeTableQuery } from "#lib/table-state.js";
    import { LIST_DEFAULTS, fetchRoleList } from "#lib/list-pages.js";
    import RequireOrg from "#lib/components/RequireOrg.svelte";
    import type { PageData } from "./$types";

    let { data }: { data: PageData } = $props();
    let user = $derived(data.user);

    // Seeded from the URL by the load, so a shared/reloaded link restores
    // the exact view.
    let query = $derived<TableQuery>(data.query);
    const pages = new CursorPages();

    let roles = $state<Role[]>([]);
    let userRoleIds = $state<string[]>([]);
    // Hold the list until the first load so its "No …" empty state doesn't
    // flash, and so a failed first load shows an error instead of it.
    let loaded = $state(false);
    let loadError = $state<string | null>(null);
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
            pages.reset();
            roles = list?.roles ?? [];
            if (list) {
                pages.settle(list, list.roles.length);
                userRoleIds = list.userRoleIds;
            }
            shownKey = keyOf();
        });
    });

    // Only the newest load may write: a slow earlier page must not replace
    // the one on screen.
    let loadSeq = 0;

    async function loadData() {
        if (!user?.activeOrgId) return;
        const orgId = user.activeOrgId;
        const seq = ++loadSeq;
        try {
            const res = await fetchRoleList(orgId, query, pages.after);
            if (seq !== loadSeq) return;
            roles = res.roles;
            pages.settle(res, roles.length);
            userRoleIds = res.userRoleIds;
            loaded = true;
            loadError = null;
        } catch (err) {
            if (loaded) toast.error(errorMessage(err, "Failed to load roles."));
            else loadError = errorMessage(err, "Failed to load roles.");
        }
    }

    function handleQueryChange(q: TableQuery) {
        if (sameTableQuery(q, query, LIST_DEFAULTS)) return;
        writeTableQuery(q, LIST_DEFAULTS);
        query = q;
        pages.reset();
    }

    // Load the page on screen when the filter or page changes. A short wait
    // folds a burst of keystrokes in the search box into one request.
    $effect(() => {
        const key = keyOf();
        if (!user?.activeOrgId) return;
        if (!can(user.permissions, "org.manage.roles")) {
            gotoForbidden("org.manage.roles");
            return;
        }
        if (key === shownKey) return;
        const t = setTimeout(() => {
            shownKey = key;
            untrack(() => loadData());
        }, 150);
        return () => clearTimeout(t);
    });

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
    {#if loadError}
        <div class="p-8">
            <ErrorState title="Couldn't load roles" message={loadError} onRetry={loadData} />
        </div>
    {:else if loaded}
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
