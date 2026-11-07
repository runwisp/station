<script lang="ts">
    import { goto } from "$app/navigation";
    import { apiClient } from "#lib/api/client.js";
    import { errorMessage, unwrap, unwrapVoid } from "#lib/api/errors.js";
    import { ErrorState } from "@runwisp/ui";
    import { toast } from "@runwisp/ui/utils/toast.svelte.js";
    import { can, gotoForbidden } from "#lib/auth/permissions.js";
    import { CursorPages, MembersListPage, type MemberRole as Role } from "@runwisp/station-ui";
    import { LIST_DEFAULTS, fetchMemberList, type MembersListRow } from "#lib/list-pages.js";
    import type { TableQuery } from "@runwisp/ui";
    import { untrack } from "svelte";
    import { sameTableQuery, writeTableQuery } from "#lib/table-state.js";
    import RequireOrg from "#lib/components/RequireOrg.svelte";

    import type { PageData } from "./$types";

    let { data }: { data: PageData } = $props();
    let user = $derived(data.user);

    // Seeded from the URL by the load, so a shared/reloaded link restores
    // the exact view.
    let query = $derived<TableQuery>(data.query);
    const pages = new CursorPages();

    let members = $state<MembersListRow[]>([]);
    let availableRoles = $state<Role[]>([]);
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
            members = list?.members ?? [];
            if (list) {
                pages.settle(list, list.members.length);
                availableRoles = list.availableRoles;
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
            const res = await fetchMemberList(orgId, query, pages.after);
            if (seq !== loadSeq) return;
            members = res.members;
            availableRoles = res.availableRoles;
            pages.settle(res, members.length);
            loaded = true;
            loadError = null;
        } catch (err) {
            if (loaded) toast.error(errorMessage(err, "Failed to load members."));
            else loadError = errorMessage(err, "Failed to load members.");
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
        if (!can(user.permissions, "members.read")) {
            gotoForbidden("members.read");
            return;
        }
        if (key === shownKey) return;
        const t = setTimeout(() => {
            shownKey = key;
            untrack(() => loadData());
        }, 150);
        return () => clearTimeout(t);
    });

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
    {#if loadError}
        <div class="p-8">
            <ErrorState title="Couldn't load members" message={loadError} onRetry={loadData} />
        </div>
    {:else if loaded}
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
