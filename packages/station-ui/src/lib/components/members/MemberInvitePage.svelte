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

<PageContainer class="space-y-8">
    <EntityDetailHeader
        title="Invite member"
        breadcrumbItems={[{ label: "Members", href: "/members" }, { label: "Invite member" }]}
        icon={UserPlus}
        meta={[{ type: "text", label: "Add a new user to your organization." }]}
        primaryAction={{
            label: "Send invitation",
            onClick: handleInvite,
            loading: isInviteSaving,
            // Once the share link is shown the invite exists; a second send would duplicate it.
            disabled: !canManage || !!inviteUrl,
            title: !canManage ? manageReason : undefined,
        }}
    />

    {#if inviteUrl}
        <section
            class="border-outline bg-surface-raised space-y-3 rounded-[3px] border p-6 shadow-sm"
        >
            <p class="text-on-surface text-sm font-medium">
                Email isn't configured. Send this link to the invitee yourself.
            </p>
            <div class="flex items-center gap-2">
                <Input
                    readonly
                    value={inviteUrl}
                    class="bg-surface text-on-surface min-w-0 flex-1 font-mono text-sm font-medium"
                />
                <Button
                    variant="secondary"
                    class="shrink-0"
                    aria-label="Copy invite link"
                    onclick={() => linkCopy.copy(inviteUrl)}
                >
                    {#snippet icon()}
                        {#if linkCopy.copied}
                            <Check size={16} class="text-success" />
                        {:else}
                            <Copy size={16} />
                        {/if}
                    {/snippet}
                </Button>
            </div>
            <LinkButton variant="secondary" href="/members">Back to members</LinkButton>
        </section>
    {/if}

    <!-- Identity (editable: this is the invite payload) -->
    <section class="border-outline bg-surface-raised rounded-[3px] border p-6 shadow-sm">
        <!-- A form so Enter sends the invite, like the header's button. -->
        <form
            class="grid max-w-2xl grid-cols-1 gap-5 md:grid-cols-2"
            onsubmit={(e) => {
                e.preventDefault();
                if (canManage && !inviteUrl) handleInvite();
            }}
        >
            <Input
                label="Full name (optional)"
                bind:value={inviteForm.name}
                placeholder="e.g. John Doe"
                hint="Will be used if user is new"
                autocomplete="off"
                maxlength={128}
            />
            <Input
                label="Email"
                bind:value={inviteForm.email}
                type="email"
                placeholder="john@example.com"
                error={emailError}
            />
            <button type="submit" class="sr-only" tabindex="-1" aria-hidden="true"></button>
        </form>
    </section>

    <!-- Access & Roles -->
    <section class="border-outline bg-surface-raised rounded-[3px] border p-6 shadow-sm">
        <MemberAccessEditor
            bind:roles={inviteForm.roles}
            bind:customPermissions={inviteForm.customPermissions}
            {availableRoles}
            {licensed}
        />
    </section>
</PageContainer>
