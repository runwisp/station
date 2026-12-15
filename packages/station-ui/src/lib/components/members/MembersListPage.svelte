<script lang="ts">
    import { toastFailure } from "../../utils/toast-failure.js";
    import PageTitle from "../PageTitle.svelte";
    import { savedPageSize } from "../../utils/page-size.js";
    import { untrack } from "svelte";
    import { MediaQuery } from "svelte/reactivity";
    import {
        Dropdown,
        Button,
        Badge,
        Avatar,
        PageContainer,
        DataGrid,
        isBlank,
        type FilterField,
        type FilterValues,
        type TableQuery,
        seedValues,
        FilterBar,
        AlertDialog,
        copyText,
    } from "@runwisp/ui";
    import CrudToolbar from "../crud/CrudToolbar.svelte";
    import CursorPager, { pagerVisible } from "../crud/CursorPager.svelte";
    import type { CursorPages } from "../../utils/cursor-pages.svelte.js";
    import { Link, Plus, SquarePen, Trash } from "@lucide/svelte";

    import type { MemberStatus, Role } from "./utils.js";
    import { LAST_OWNER_REASON, requiresPermission } from "./utils.js";
    import { toast } from "@runwisp/ui/utils/toast.svelte.js";
    import { can } from "@runwisp/station-common";

    interface MemberRow {
        id: string;
        userId?: string | null;
        roles: string[];
        permissions: string[];
        status: MemberStatus;
        invitedEmail?: string | null;
        invitedName?: string | null;
        lastOwner?: boolean;
        user: {
            name: string;
            email: string;
            image?: string | null;
            id: string;
        } | null;
    }

    let {
        members = [],
        pages,
        availableRoles = [],
        userPermissions = [],
        onCreate,
        onEdit,
        onDelete,
        onCopyInviteLink,
        initialQuery,
        onQueryChange,
        currentUserId,
    } = $props<{
        members: MemberRow[];
        /** Where the host stands in the paged list; it loads the page on screen. */
        pages: CursorPages;
        availableRoles: Role[];
        userPermissions?: string[];
        onCreate: () => void;
        onEdit: (member: MemberRow) => void;
        onDelete: (ids: string[]) => Promise<void>;
        /** Replaces a pending invite's link and resolves to the new one. Omit when invites are emailed. */
        onCopyInviteLink?: (member: MemberRow) => Promise<string>;
        initialQuery?: TableQuery;
        onQueryChange?: (query: TableQuery) => void;
        /** The viewer's user id: their own row can't be removed here (that's leaving). */
        currentUserId?: string;
    }>();

    const canInvite = $derived(can(userPermissions, "members.manage.invite"));
    const canEdit = $derived(can(userPermissions, "members.manage.edit"));
    const canRemove = $derived(can(userPermissions, "members.manage.remove"));
    const inviteReason = requiresPermission("members.manage.invite");
    const editReason = requiresPermission("members.manage.edit");
    const removeReason = requiresPermission("members.manage.remove");

    // Role options are runtime data, so the spec is derived. Both filters run
    // on the station, over every member of the org.
    const filterFields = $derived<FilterField[]>([
        {
            type: "search",
            key: "q",
            fields: ["user.name", "user.email", "invitedEmail", "invitedName"],
            placeholder: "Filter members…",
        },
        {
            type: "select",
            key: "role",
            label: "Role",
            primary: true,
            options: [
                { value: "all", label: "All roles" },
                ...availableRoles.map((r: Role) => ({ value: r.id, label: r.name })),
            ],
        },
    ]);

    // Seed once from the host's initial (URL-derived) query; untracked reads
    // (neither mutates after mount) avoid state_referenced_locally. filterFields
    // is derived, but seedValues only reads its static keys.
    const iq = untrack(() => initialQuery);

    let selectedRows = $state<MemberRow[]>([]);
    let filterValues = $state<FilterValues>(
        seedValues(
            untrack(() => filterFields),
            iq?.values,
        ),
    );
    let currentPageSize = $state(iq?.pageSize ?? savedPageSize());
    let isListLoading = $state(false);
    let listConfirmOpen = $state(false);
    let listToDeleteIds = $state<string[]>([]);
    // A new invite link replaces the one already sent, so it asks first.
    let inviteLinkOpen = $state(false);
    let inviteLinkRow = $state<MemberRow | undefined>(undefined);

    const filtering = $derived(Object.values(filterValues).some((v) => !isBlank(v) && v !== "all"));
    // A selection belongs to the page it was made on.
    $effect(() => {
        void pages.after;
        selectedRows = [];
    });

    const query = $derived<TableQuery>({
        values: { ...filterValues },
        page: 1,
        pageSize: currentPageSize,
    });
    $effect(() => onQueryChange?.(query));

    function isSelf(row: MemberRow): boolean {
        return !!currentUserId && row.userId === currentUserId;
    }

    // The one member a single remove is about, for naming them in the dialog.
    const deleteTarget = $derived(
        listToDeleteIds.length === 1
            ? members.find((m: MemberRow) => m.id === listToDeleteIds[0])
            : undefined,
    );

    // The last owner and you can't be removed here; the server would reject
    // them after removing the rest.
    const removable = $derived(selectedRows.filter((row) => !row.lastOwner && !isSelf(row)));

    const SELF_REASON = "To leave this organization, use Settings.";

    function listPromptDelete(ids: string[]) {
        listToDeleteIds = ids;
        listConfirmOpen = true;
    }

    async function copyInviteLink(row: MemberRow) {
        try {
            const url = await onCopyInviteLink!(row);
            if (await copyText(url)) {
                toast.success("Invite link copied");
            } else {
                // No clipboard access (the copy ran too long after the click): let them copy it.
                window.prompt("Copy the invite link:", url);
            }
        } catch (err) {
            toastFailure(err, "Failed to create an invite link");
        }
    }

    async function listConfirmDelete() {
        listConfirmOpen = false;
        isListLoading = true;
        try {
            await onDelete(listToDeleteIds);
            selectedRows = [];
        } catch (err) {
            toastFailure(err, "Failed to remove members");
        } finally {
            isListLoading = false;
        }
    }
    // A phone has no room for bulk selection; each row's menu still acts on it.
    const notPhone = new MediaQuery("min-width: 640px");
</script>

{#snippet memberNameCell(row: MemberRow)}
    <button
        type="button"
        class="flex cursor-pointer items-center gap-3 text-left hover:opacity-75"
        onclick={() => onEdit(row)}
    >
        <Avatar
            name={row.user?.name ?? row.invitedName ?? row.invitedEmail ?? "Unknown"}
            src={row.user?.image ?? undefined}
            size="sm"
        />
        <div class="min-w-0">
            <div class="text-on-surface flex items-center gap-2 truncate font-medium">
                {row.user?.name ?? row.invitedName ?? "Invited member"}
                <!-- Active is the norm; only a pending invite is marked. -->
                {#if row.status === "invited"}
                    <Badge variant="warning" size="sm">Invited</Badge>
                {/if}
            </div>
            <div class="text-on-surface-muted truncate text-xs">
                {row.user?.email ?? row.invitedEmail}
            </div>
        </div>
    </button>
{/snippet}

{#snippet memberRolesCell(row: MemberRow)}
    <div class="flex flex-wrap gap-1">
        {#each row.roles as r (r)}
            <Badge variant={r === "owner" ? "primary" : "default"} size="sm" class="capitalize"
                >{availableRoles.find((x: Role) => x.id === r)?.name || r}</Badge
            >
        {/each}
        {#if row.permissions.length > 0}
            <Badge variant="warning" size="sm" dot>Custom</Badge>
        {/if}
    </div>
{/snippet}

{#snippet memberRowAction(row: MemberRow)}
    <Dropdown
        triggerLabel={`Actions for ${row.user?.name ?? row.invitedEmail ?? "member"}`}
        items={[
            {
                label: "Edit",
                icon: SquarePen,
                onClick: () => onEdit(row),
                disabled: !canEdit,
                // TODO(disabledReason): move this title to the Dropdown's disabledReason.
                title: !canEdit ? editReason : undefined,
            },
            ...(onCopyInviteLink && row.status === "invited"
                ? [
                      {
                          label: "Create new invite link",
                          icon: Link,
                          onClick: () => {
                              inviteLinkRow = row;
                              inviteLinkOpen = true;
                          },
                          disabled: !canInvite,
                          // TODO(disabledReason): move this title to the Dropdown's disabledReason.
                          title: !canInvite ? inviteReason : undefined,
                      },
                  ]
                : []),
            { divider: true },
            {
                label: "Remove",
                icon: Trash,
                danger: true,
                disabled: !canRemove || row.lastOwner || isSelf(row),
                // TODO(disabledReason): move this title to the Dropdown's disabledReason.
                title: !canRemove
                    ? removeReason
                    : row.lastOwner
                      ? LAST_OWNER_REASON
                      : isSelf(row)
                        ? SELF_REASON
                        : undefined,
                onClick: () => listPromptDelete([row.id]),
            },
        ]}
    />
{/snippet}

<PageContainer>
    <PageTitle title="Members">
        {#snippet actions()}
            <Button
                size="sm"
                variant="primary"
                onclick={onCreate}
                disabled={!canInvite}
                title={!canInvite ? inviteReason : undefined}
            >
                {#snippet icon()}<Plus size={16} />{/snippet}
                Invite member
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
                    disabled={!canRemove || removable.length === 0}
                    title={!canRemove
                        ? removeReason
                        : removable.length > 0
                          ? undefined
                          : selectedRows.some((row) => row.lastOwner)
                            ? LAST_OWNER_REASON
                            : SELF_REASON}
                    onclick={() => listPromptDelete(removable.map((row) => row.id))}
                >
                    {#snippet icon()}<Trash size={14} />{/snippet} Remove {count}
                </Button>
            {/snippet}
        </CrudToolbar>

        {#snippet pager()}
            <CursorPager {pages} count={members.length} bind:pageSize={currentPageSize} />
        {/snippet}
        <DataGrid
            footer={pagerVisible(pages, members.length) ? pager : undefined}
            emptyMessage={filtering ? "No members match your filters." : "No members."}
            columns={[
                {
                    key: "user.name",
                    label: "User",
                    render: memberNameCell,
                },
                {
                    key: "roles",
                    label: "Roles",
                    render: memberRolesCell,
                    width: "300px",
                },
            ]}
            data={members}
            selectable={notPhone.current && canRemove}
            bind:selectedRows
            stickyHeader
            loading={isListLoading}
        >
            {#snippet rowAction(row)}
                {@render memberRowAction(row)}
            {/snippet}
        </DataGrid>
    </div>

    <AlertDialog
        bind:open={listConfirmOpen}
        title={deleteTarget?.status === "invited" ? "Cancel invite?" : "Remove access?"}
        confirmLabel={deleteTarget?.status === "invited" ? "Cancel invite" : "Remove"}
        cancelLabel={deleteTarget?.status === "invited" ? "Keep invite" : "Cancel"}
        onConfirm={listConfirmDelete}
    >
        <div class="text-on-surface-muted">
            {#if deleteTarget?.status === "invited"}
                The invite for <strong
                    >{deleteTarget.invitedEmail ?? deleteTarget.invitedName}</strong
                > stops working.
            {:else if deleteTarget}
                Remove <strong
                    >{deleteTarget.user?.name ?? deleteTarget.user?.email ?? "this member"}</strong
                >? They lose access immediately.
            {:else}
                Remove <strong>{listToDeleteIds.length} members</strong>? They lose access
                immediately.
            {/if}
        </div>
    </AlertDialog>

    <AlertDialog
        bind:open={inviteLinkOpen}
        title="Create a new invite link?"
        confirmLabel="Create and copy"
        confirmVariant="primary"
        onConfirm={() => copyInviteLink(inviteLinkRow!)}
    >
        <div class="text-on-surface-muted">
            The link you sent earlier to <strong
                >{inviteLinkRow?.invitedEmail ?? inviteLinkRow?.invitedName}</strong
            > will stop working.
        </div>
    </AlertDialog>
</PageContainer>
