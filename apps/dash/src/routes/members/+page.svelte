<script lang="ts">
    import { goto } from "$app/navigation";
    import { apiClient } from "#lib/api/client.js";
    import { unwrap, unwrapVoid } from "#lib/api/errors.js";
    import { ErrorState } from "@runwisp/ui";
    import { can, gotoForbidden } from "#lib/auth/permissions.js";
    import { MembersListPage } from "@runwisp/station-ui";
    import { LIST_DEFAULTS, fetchMemberList, type MembersListRow } from "#lib/list-pages.js";
    import type { TableQuery } from "@runwisp/ui";
    import { untrack } from "svelte";
    import { sameTableQuery, writeTableQuery } from "#lib/table-state.js";
    import { PagedList } from "#lib/paged-list.svelte.js";
    import RequireOrg from "#lib/components/RequireOrg.svelte";

    import type { PageData } from "./$types";

    let { data }: { data: PageData } = $props();
    let user = $derived(data.user);

    // Seeded from the URL by the load, so a shared/reloaded link restores
    // the exact view.
    let query = $derived<TableQuery>(data.query);
    let allowed = $derived(!!user?.activeOrgId && can(user.permissions, "members.read"));
    const list = new PagedList(
        (after) => (allowed ? fetchMemberList(user!.activeOrgId!, query, after) : undefined),
        () => query,
        (p) => p.members,
        "Failed to load members.",
    );
    let members = $derived(list.page?.members ?? []);
    let availableRoles = $derived(list.page?.availableRoles ?? []);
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
    // The filter and page live in the URL, so back from a member or a
    // reload returns to them.
    $effect(() => writeTableQuery(query, LIST_DEFAULTS, { after: pages.trail }));

    $effect(() => {
        if (user?.activeOrgId && !allowed) gotoForbidden("members.read");
    });
    // Load the page on screen when the filter or page changes. A short wait
    // folds a burst of keystrokes in the search box into one request.
    $effect(() => list.refetch(allowed, 150));

    function handleCreate() {
        goto("/members/invite");
    }

    function handleEdit(row: MembersListRow) {
        // Your own membership isn't editable; your profile is.
        goto(row.userId === user?.id ? "/profile" : `/members/${row.id}`);
    }

    async function handleCopyInviteLink(row: MembersListRow): Promise<string> {
        const res = unwrap(
            await apiClient.POST("/api/v1/orgs/{orgId}/members/{memberId}/invite-link", {
                params: { path: { orgId: user!.activeOrgId!, memberId: row.id } },
            }),
        );
        // Root-relative while the station knows no dashboard URL.
        return new URL(res.inviteUrl, window.location.origin).toString();
    }

    async function handleDelete(ids: string[]) {
        if (!user?.activeOrgId) return;
        const orgId = user.activeOrgId;
        // unwrapVoid so any failed delete rejects and MembersListPage reports
        // it instead of toasting a false success (matches the tasks list).
        // Reload even when one delete fails: the others went through and must
        // disappear from the list. The rejection still reaches the page's toast.
        try {
            await Promise.all(
                ids.map(async (memberId) =>
                    unwrapVoid(
                        await apiClient.DELETE("/api/v1/orgs/{orgId}/members/{memberId}", {
                            params: { path: { orgId, memberId } },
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
            <ErrorState title="Couldn't load members" message={list.error} onRetry={loadData} />
        </div>
    {:else if list.loaded}
        <MembersListPage
            {members}
            {pages}
            {availableRoles}
            userPermissions={user!.permissions}
            currentUserId={user!.id}
            onCreate={handleCreate}
            onEdit={handleEdit}
            onDelete={handleDelete}
            onCopyInviteLink={user!.instance.emailEnabled ? undefined : handleCopyInviteLink}
            initialQuery={data.query}
            onQueryChange={handleQueryChange}
        />
    {/if}
</RequireOrg>
