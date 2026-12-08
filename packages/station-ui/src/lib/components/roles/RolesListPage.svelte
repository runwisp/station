<script lang="ts">
    import PageTitle from "../PageTitle.svelte";
    import { savedPageSize } from "../../utils/page-size.js";
    import { untrack } from "svelte";
    import { MediaQuery } from "svelte/reactivity";
    import {
        Dropdown,
        Button,
        Badge,
        PageContainer,
        DataGrid,
        type FilterField,
        type FilterValues,
        type TableQuery,
        seedValues,
        FilterBar,
        AlertDialog,
        Link,
    } from "@runwisp/ui";
    import CrudToolbar from "../crud/CrudToolbar.svelte";
    import CursorPager, { pagerVisible } from "../crud/CursorPager.svelte";
    import type { CursorPages } from "../../utils/cursor-pages.svelte.js";
    import { Plus, SquarePen, Trash } from "@lucide/svelte";

    import type { Role } from "./utils.js";
    import { LICENSE_ROLES_REASON, MANAGE_ROLES_REASON } from "./utils.js";
    import { toast } from "@runwisp/ui/utils/toast.svelte.js";
    import { extractErrorMessage } from "@runwisp/ui/utils/error.js";
    import { alreadyReported, can } from "@runwisp/station-common";

    let {
        roles = [] as Role[],
        pages,
        userRoleIds = [] as string[], // content: IDs of roles the current user possesses
        userPermissions = [] as string[],
        onCreate,
        onEdit,
        onDelete,
        initialQuery,
        onQueryChange,
        licensed = true,
    } = $props<{
        roles: Role[];
        /** Where the host stands in the paged list; it loads the page on screen. */
        pages: CursorPages;
        userRoleIds?: string[];
        userPermissions?: string[];
        onCreate: () => void;
        onEdit: (role: Role) => void;
        onDelete: (ids: string[]) => Promise<void>;
        initialQuery?: TableQuery;
        onQueryChange?: (query: TableQuery) => void;
        /** A license is in force; without one no role can be created. */
        licensed?: boolean;
    }>();

    const canManage = $derived(can(userPermissions, "org.manage.roles"));
    const manageReason = MANAGE_ROLES_REASON;

    const filterFields: FilterField[] = [
        {
            type: "search",
            key: "q",
            fields: ["name", "description"],
            placeholder: "Search roles…",
        },
    ];

    // Seed once from the host's initial (URL-derived) query; it never mutates
    // after mount, so an untracked read is correct (and avoids a spurious
    // state_referenced_locally warning).
    const iq = untrack(() => initialQuery);

    let selectedRows = $state<Role[]>([]);
    let filterValues = $state<FilterValues>(seedValues(filterFields, iq?.values));
    let currentPageSize = $state(iq?.pageSize ?? savedPageSize());
    let isListLoading = $state(false);
    let listConfirmOpen = $state(false);
    let listToDeleteIds = $state<string[]>([]);

    // A selection belongs to the page it was made on.
    $effect(() => {
        void pages.after;
        selectedRows = [];
    });

    // Emit the current query so the host can mirror it to the URL and load
    // the matching page; the station filters, in name order.
    const query = $derived<TableQuery>({
        values: { ...filterValues },
        page: 1,
        pageSize: currentPageSize,
    });
    $effect(() => onQueryChange?.(query));

    // Why a role can't be removed here, if it can't. The server refuses to
    // delete a role someone still holds.
    function removeBlockedReason(row: Role): string | undefined {
        if (!canManage) return manageReason;
        if (userRoleIds.includes(row.id)) return "You cannot remove your own role";
        if (row.memberCount)
            return `${row.memberCount === 1 ? "1 member has" : `${row.memberCount} members have`} this role. Take it away from them first.`;
        return undefined;
    }

    function listPromptDelete(ids: string[]) {
        const inUse = roles.filter((r: Role) => ids.includes(r.id) && r.memberCount);
        if (inUse.length > 0) {
            toast.info(
                `Still assigned, so not removed: ${inUse.map((r: Role) => r.name).join(", ")}`,
            );
            ids = ids.filter((id) => !inUse.some((r: Role) => r.id === id));
            if (ids.length === 0) return;
        }
        // Filter out own roles
        const ownRoles = roles
            .filter((r: Role) => ids.includes(r.id) && userRoleIds.includes(r.id))
            .map((r: Role) => r.name);

        if (ownRoles.length > 0) {
            toast.warning(`Cannot delete your own roles: ${ownRoles.join(", ")}`);
            // Only delete non-own
            const validIds = ids.filter((id) => !userRoleIds.includes(id));
            if (validIds.length === 0) return;
            listToDeleteIds = validIds;
        } else {
            listToDeleteIds = ids;
        }

        if (listToDeleteIds.length > 0) {
            listConfirmOpen = true;
        }
    }

    async function listConfirmDelete() {
        listConfirmOpen = false;
        isListLoading = true;
        try {
            await onDelete(listToDeleteIds);
            selectedRows = [];
            toast.success("Roles removed");
        } catch (err) {
            if (!alreadyReported(err))
                toast.error(extractErrorMessage(err, "Failed to remove roles"));
        } finally {
            isListLoading = false;
        }
    }
    // A phone has no room for bulk selection (each row's menu still acts on
    // it) or the permissions column.
    const notPhone = new MediaQuery("min-width: 640px");
</script>

{#snippet roleNameCell(row: Role)}
    <button
        type="button"
        class="block w-full cursor-pointer text-left hover:opacity-75"
        onclick={() => onEdit(row)}
    >
        <div class="flex items-center gap-2 whitespace-nowrap">
            <span class="text-on-surface font-medium">{row.name}</span>
            {#if userRoleIds.includes(row.id)}
                <Badge variant="info" size="sm">My role</Badge>
            {/if}
        </div>
        <!-- w-0 min-w-full: the description fills the column and truncates
             instead of widening the table; the name line above sets the
             column's minimum. -->
        <div class="text-on-surface-muted w-0 min-w-full truncate text-xs">{row.description}</div>
    </button>
{/snippet}

{#snippet permissionsCell(row: Role)}
    <!-- "*" is every permission: "1 permission" beside it read as the opposite. -->
    <div class="flex items-center gap-2">
        {#if row.permissions.includes("*")}
            <Badge variant="warning" size="sm">Full access</Badge>
        {:else}
            <Badge variant="default" size="sm"
                >{`${row.permissions.length} permission${row.permissions.length === 1 ? "" : "s"}`}</Badge
            >
        {/if}
    </div>
{/snippet}

{#snippet membersCell(row: Role)}
    {@const invited = row.invitedCount ?? 0}
    {#if row.memberCount}
        <Link href="/members?role={encodeURIComponent(row.id)}" variant="muted">
            {row.memberCount - invited}{#if invited}
                <span>(+{invited} invited)</span>{/if}
        </Link>
    {:else}
        0
    {/if}
{/snippet}

{#snippet roleRowAction(row: Role)}
    <Dropdown
        triggerLabel={`Actions for ${row.name}`}
        items={[
            {
                label: "Edit role",
                icon: SquarePen,
                onClick: () => onEdit(row),
                disabled: !canManage || userRoleIds.includes(row.id),
                title: userRoleIds.includes(row.id)
                    ? "You cannot edit your own role"
                    : !canManage
                      ? manageReason
                      : undefined,
            },
            { divider: true },
            {
                label: "Remove",
                icon: Trash,
                danger: true,
                disabled: !!removeBlockedReason(row),
                title: removeBlockedReason(row),
                onClick: () => listPromptDelete([row.id]),
            },
        ]}
    />
{/snippet}

<PageContainer>
    <PageTitle title="Roles">
        {#snippet actions()}
            <Button
                size="sm"
                variant="primary"
                onclick={onCreate}
                disabled={!canManage || !licensed}
                title={!canManage ? manageReason : !licensed ? LICENSE_ROLES_REASON : undefined}
            >
                {#snippet icon()}<Plus size={16} />{/snippet}
                Create role
            </Button>
        {/snippet}
    </PageTitle>

    <div class="flex flex-col space-y-4">
        <CrudToolbar
            selectedCount={selectedRows.length}
            onClearSelection={() => (selectedRows = [])}
        >
            {#snippet filters()}
                <FilterBar fields={filterFields} bind:values={filterValues} />
            {/snippet}
            {#snippet bulkActions(count)}
                <Button
                    variant="secondary"
                    size="sm"
                    disabled={!canManage}
                    title={!canManage ? manageReason : undefined}
                    onclick={() => listPromptDelete(selectedRows.map((m) => m.id))}
                >
                    {#snippet icon()}<Trash size={14} />{/snippet} Remove {count}
                </Button>
            {/snippet}
        </CrudToolbar>

        <DataGrid
            footer={pagerVisible(pages, roles.length) ? pager : undefined}
            emptyMessage="No roles match your search."
            columns={[
                {
                    key: "name",
                    label: "Role",
                    width: "100%",
                    render: roleNameCell,
                },
                // On a phone the description says what the role can do.
                ...(notPhone.current
                    ? [{ key: "permissions", label: "Permissions", render: permissionsCell }]
                    : []),
                { key: "memberCount", label: "Members", render: membersCell },
            ]}
            data={roles}
            selectable={notPhone.current && canManage}
            bind:selectedRows
            stickyHeader
            loading={isListLoading}
        >
            {#snippet rowAction(row)}
                {@render roleRowAction(row)}
            {/snippet}
        </DataGrid>
    </div>

    <AlertDialog
        bind:open={listConfirmOpen}
        title={listToDeleteIds.length === 1 ? "Delete role?" : "Delete roles?"}
        confirmLabel="Delete role"
        onConfirm={listConfirmDelete}
    >
        <div class="text-on-surface-muted">
            Delete <strong
                >{listToDeleteIds.length === 1
                    ? (roles.find((r: Role) => r.id === listToDeleteIds[0])?.name ?? "this role")
                    : `${listToDeleteIds.length} roles`}</strong
            >? This can't be undone.
        </div>
    </AlertDialog>
</PageContainer>

{#snippet pager()}
    <CursorPager {pages} count={roles.length} bind:pageSize={currentPageSize} />
{/snippet}
