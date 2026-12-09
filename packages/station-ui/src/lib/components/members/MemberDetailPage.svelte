<script lang="ts">
    import { onMount, type Snippet } from "svelte";
    import { Avatar, StatusIndicator, PageContainer, AlertDialog, copyText } from "@runwisp/ui";
    import EntityDetailHeader, { type HeaderMetaItem } from "../EntityDetailHeader.svelte";
    import { Link, Mail, User } from "@lucide/svelte";
    import { LAST_OWNER_REASON, requiresPermission } from "./utils.js";
    import type { RoleId, MemberStatus, Role, Member } from "./utils.js";
    import { toast } from "@runwisp/ui/utils/toast.svelte.js";
    import { extractErrorMessage } from "@runwisp/ui/utils/error.js";
    import { alreadyReported, can } from "@runwisp/station-common";
    import MemberAccessEditor from "./MemberAccessEditor.svelte";
    import { DetailPageState } from "../crud/detail-state.svelte.js";
    import { pickMemberEditFields, createMemberEditSnapshot } from "./member-detail-state.js";
    import { isDraftPayload } from "../../utils/detail-state.js";

    type MemberForm = ReturnType<typeof pickMemberEditFields>;

    let {
        member,
        availableRoles = [],
        userPermissions = [],
        licensed = true,
        onSave,
        onDelete,
        onResendInvite,
        onCopyInviteLink,
        activity,
    } = $props<{
        member: Member;
        availableRoles: Role[];
        userPermissions?: string[];
        /** A license is in force; without one a member gets no permissions of their own. */
        licensed?: boolean;
        onSave: (data: {
            name: string;
            email: string;
            roles: RoleId[];
            customPermissions: string[];
            status: MemberStatus;
        }) => Promise<void>;
        onDelete: (id: string) => Promise<void>;
        /** Omit when invites can't be emailed; the button only shows for pending invites. */
        onResendInvite?: () => Promise<void>;
        /** When invites can't be emailed: mints a fresh invite link to share by hand. */
        onCopyInviteLink?: () => Promise<string>;
        /** What the member changed lately; shown under their access when given. */
        activity?: Snippet;
    }>();

    // Why the access can't be edited here, if it can't.
    const lockedReason = $derived(
        !can(userPermissions, "members.manage.edit")
            ? requiresPermission("members.manage.edit")
            : member.lastOwner
              ? LAST_OWNER_REASON
              : undefined,
    );
    const canRemove = $derived(can(userPermissions, "members.manage.remove") && !member.lastOwner);
    const inviteReason = $derived(
        can(userPermissions, "members.manage.invite")
            ? undefined
            : requiresPermission("members.manage.invite"),
    );

    const pageState = new DetailPageState<Member, MemberForm>({
        entityKey: "member",
        draftKeyPrefix: "runwisp:member-detail-draft",
        pickFormFields: pickMemberEditFields,
        createSnapshot: createMemberEditSnapshot,
        isDraftPayload: isDraftPayload<MemberForm>,
    });
    // Populate form before first render so reactive reads don't see an empty {}.
    $effect.pre(() => {
        pageState.loadEntity(member, member.id);
    });

    $effect(() => {
        pageState.$effect_persistDraft();
    });

    onMount(() => pageState.attachNavigationProtection());

    function handleWindowKeydown(event: KeyboardEvent) {
        pageState.handleWindowKeydown(event, handleSave);
    }

    async function handleSave() {
        // A failure throws through to pageState, which toasts it once.
        await pageState.handleSave(async () => {
            await onSave(pageState.form);
            return { success: true };
        });
    }

    const statusVariant = $derived(
        pageState.form.status === "active"
            ? "success"
            : pageState.form.status === "invited"
              ? "pending"
              : "paused",
    );

    // Identity (name, email, status) is read-only on this page (the members
    // endpoint only persists roles + permissions), so it lives in the header +
    // identity card, not in editable inputs. Access is the one editable concern.
    let isResending = $state(false);
    async function handleResendInvite() {
        isResending = true;
        try {
            await onResendInvite?.();
            toast.success(`Invite re-sent to ${member.email}`);
        } catch (err) {
            if (!alreadyReported(err))
                toast.error(extractErrorMessage(err, "Failed to re-send invite"));
        } finally {
            isResending = false;
        }
    }

    // A new invite link replaces the one already sent, so it asks first.
    let inviteLinkOpen = $state(false);
    let isCopying = $state(false);
    async function handleCopyInviteLink() {
        isCopying = true;
        try {
            const url = await onCopyInviteLink!();
            if (await copyText(url)) {
                toast.success("Invite link copied. Links shared earlier no longer work.");
            } else {
                // No clipboard access (the copy ran too long after the click): let them copy it.
                window.prompt("Copy the invite link:", url);
            }
        } catch (err) {
            if (!alreadyReported(err))
                toast.error(extractErrorMessage(err, "Failed to create an invite link"));
        } finally {
            isCopying = false;
        }
    }

    const headerMeta = $derived<HeaderMetaItem[]>([
        {
            type: "status",
            label: pageState.form.status.charAt(0).toUpperCase() + pageState.form.status.slice(1),
            variant: statusVariant,
        },
    ]);
</script>

<svelte:window onkeydown={handleWindowKeydown} />

<PageContainer class="space-y-5">
    <EntityDetailHeader
        title={pageState.form.name || "Loading…"}
        breadcrumbItems={[
            { label: "Members", href: "/members" },
            { label: pageState.form.name || "Member details" },
        ]}
        icon={User}
        meta={headerMeta}
        deleteAction={canRemove
            ? {
                  label: "Remove member",
                  modalTitle: "Remove member?",
                  modalDescription: `Are you sure you want to remove ${pageState.form.name}? They will lose all access immediately.`,
                  // The host toasts a failure; rethrowing keeps the dialog open.
                  onDelete: () => onDelete(member.id),
              }
            : undefined}
        secondaryAction={member.status !== "invited"
            ? undefined
            : onResendInvite
              ? {
                    label: "Re-send invite",
                    icon: Mail,
                    onClick: handleResendInvite,
                    loading: isResending,
                    disabled: !!inviteReason,
                    title: inviteReason,
                }
              : onCopyInviteLink
                ? {
                      label: "Create new invite link",
                      icon: Link,
                      onClick: () => {
                          inviteLinkOpen = true;
                      },
                      loading: isCopying,
                      disabled: !!inviteReason,
                      title: inviteReason,
                  }
                : undefined}
        primaryAction={{
            label: pageState.hasUnsavedChanges ? "Save changes" : "Saved",
            onClick: handleSave,
            loading: pageState.isSaving,
            disabled: !pageState.hasUnsavedChanges || !!lockedReason,
            title: lockedReason,
            shortcut: true,
            dot: pageState.hasUnsavedChanges,
        }}
    />

    <!-- Identity (read-only) -->
    <section class="bg-surface-raised shadow-card flex items-center gap-4 rounded-[3px] p-6">
        <Avatar name={pageState.form.name} src={member.avatarUrl} size="lg" />
        <div class="min-w-0 flex-1">
            <div class="text-on-surface truncate text-lg font-semibold">
                {pageState.form.name}
            </div>
            <div class="text-on-surface-muted truncate text-sm">{pageState.form.email}</div>
        </div>
        <StatusIndicator
            status={statusVariant}
            label={pageState.form.status.charAt(0).toUpperCase() + pageState.form.status.slice(1)}
        />
    </section>

    <!-- Access & Roles (editable) -->
    <section class="bg-surface-raised shadow-card rounded-[3px] p-6">
        {#if lockedReason}
            <p class="text-on-surface-muted mb-4 text-sm">{lockedReason}</p>
        {/if}
        <!-- A disabled fieldset natively disables every control inside the editor. -->
        <fieldset disabled={!!lockedReason} class="disabled:opacity-60">
            <MemberAccessEditor
                bind:roles={pageState.form.roles}
                bind:customPermissions={pageState.form.customPermissions}
                {availableRoles}
                {licensed}
            />
        </fieldset>
    </section>

    {@render activity?.()}
</PageContainer>

<AlertDialog
    bind:open={pageState.leaveGuardModalOpen}
    title="Leave with unsaved changes?"
    description="You have unsaved member edits. If you leave now, those changes will be lost."
    confirmLabel="Leave without saving"
    cancelLabel="Stay"
    confirmVariant="danger"
    onConfirm={() => pageState.confirmLeaveNavigation()}
    onCancel={() => pageState.cancelLeaveNavigation()}
/>

<AlertDialog
    bind:open={inviteLinkOpen}
    title="Create a new invite link?"
    description={`The link you sent earlier to ${member.email} will stop working.`}
    confirmLabel="Create and copy"
    confirmVariant="primary"
    onConfirm={handleCopyInviteLink}
/>
