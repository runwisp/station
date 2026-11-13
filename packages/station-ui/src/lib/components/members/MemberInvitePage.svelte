<script lang="ts">
    import { Button, CopyFeedback, Input, LinkButton, PageContainer } from "@runwisp/ui";
    import EntityDetailHeader from "../EntityDetailHeader.svelte";
    import { Check, Copy, UserPlus } from "@lucide/svelte";
    import { requiresPermission } from "./utils.js";
    import type { RoleId, MemberStatus, Role } from "./utils.js";
    import { toast } from "@runwisp/ui/utils/toast.svelte.js";
    import { extractErrorMessage } from "@runwisp/ui/utils/error.js";
    import { alreadyReported, can } from "@runwisp/station-common";
    import MemberAccessEditor from "./MemberAccessEditor.svelte";

    let {
        availableRoles = [],
        userPermissions = [],
        licensed = true,
        onSave,
    } = $props<{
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
        }) => Promise<{ inviteUrl?: string } | void>;
    }>();

    const canManage = $derived(can(userPermissions, "members.manage.invite"));
    const manageReason = requiresPermission("members.manage.invite");

    let inviteForm = $state({
        name: "",
        email: "",
        roles: [] as RoleId[],
        customPermissions: [] as string[],
        status: "invited" as MemberStatus,
    });

    // Role ids are server-generated, so the "Developer" default can only be
    // picked once roles arrive. Done once: clearing it later must stick.
    let rolesDefaulted = false;
    $effect(() => {
        if (rolesDefaulted || availableRoles.length === 0) return;
        rolesDefaulted = true;
        const developer = availableRoles.find((r: Role) => r.name === "Developer");
        if (developer && inviteForm.roles.length === 0) inviteForm.roles = [developer.id];
    });

    let emailError = $state("");
    let isInviteSaving = $state(false);
    // Set when the server could not email the invite (SMTP off); the inviter
    // must deliver the link themselves.
    let inviteUrl = $state("");
    const linkCopy = new CopyFeedback();

    async function handleInvite() {
        const email = inviteForm.email.trim();
        // The shape check type="email" does, so a typo fails here instead of at the server.
        emailError = !email
            ? "Email is required"
            : /^[^\s@]+@[^\s@]+\.[^\s@]+$/.test(email)
              ? ""
              : "Enter a valid email address, e.g. name@example.com";
        if (emailError) return;
        if (inviteForm.roles.length === 0 && inviteForm.customPermissions.length === 0) {
            toast.warning("Pick at least one role, or the member won't be able to do anything.");
            return;
        }
        isInviteSaving = true;
        try {
            inviteUrl = (await onSave(inviteForm))?.inviteUrl ?? "";
            toast.success(
                inviteUrl
                    ? "Invite created. Share the link below."
                    : `Invitation sent to ${inviteForm.email}`,
            );
        } catch (err) {
            if (!alreadyReported(err))
                toast.error(extractErrorMessage(err, "Failed to invite member"));
        } finally {
            isInviteSaving = false;
        }
    }
</script>

