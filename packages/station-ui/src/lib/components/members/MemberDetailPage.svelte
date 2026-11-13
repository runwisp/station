<script lang="ts">
    import { onMount } from "svelte";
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

