<script lang="ts">
    import { savedPageSize } from "../../utils/page-size.js";
    import { untrack } from "svelte";
    import {
        Dropdown,
        Button,
        Badge,
        Avatar,
        StatusIndicator,
        PageContainer,
        PageHeader,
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
    import CursorPager from "../crud/CursorPager.svelte";
    import type { CursorPages } from "../../utils/cursor-pages.svelte.js";
    import { Link, Plus, SquarePen, Trash } from "@lucide/svelte";

    import type { MemberStatus, Role } from "./utils.js";
    import { LAST_OWNER_REASON, requiresPermission } from "./utils.js";
    import { toast } from "@runwisp/ui/utils/toast.svelte.js";
    import { extractErrorMessage } from "@runwisp/ui/utils/error.js";
    import { alreadyReported, can } from "@runwisp/station-common";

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

    function listPromptDelete(ids: string[]) {
        if (ids.length === 0) {
            toast.info(LAST_OWNER_REASON);
            return;
        }
        listToDeleteIds = ids;
        listConfirmOpen = true;
    }

    async function copyInviteLink(row: MemberRow) {
        try {
            const url = await onCopyInviteLink!(row);
            if (await copyText(url)) {
                toast.success("Invite link copied. Links shared earlier no longer work.");
            } else {
                // No clipboard access (the copy ran too long after the click): let them copy it.
                window.prompt("Copy the invite link:", url);
            }
        } catch (err) {
            if (!alreadyReported(err))
                toast.error(extractErrorMessage(err, "Failed to create an invite link"));
        }
    }

    async function listConfirmDelete() {
        listConfirmOpen = false;
        isListLoading = true;
        try {
            await onDelete(listToDeleteIds);
            selectedRows = [];
            toast.success("Members removed");
        } catch (err) {
            if (!alreadyReported(err))
                toast.error(extractErrorMessage(err, "Failed to remove members"));
        } finally {
            isListLoading = false;
        }
    }
</script>

{#snippet memberNameCell(row: MemberRow)}
    <button
        type="button"
        class="flex cursor-pointer items-center gap-3 text-left transition-opacity hover:opacity-75"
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

{#snippet memberStatusCell(row: MemberRow)}
    <StatusIndicator
        status={row.status === "active"
            ? "success"
            : row.status === "invited"
              ? "pending"
              : "paused"}
        label={row.status.charAt(0).toUpperCase() + row.status.slice(1)}
        size="sm"
    />
{/snippet}

