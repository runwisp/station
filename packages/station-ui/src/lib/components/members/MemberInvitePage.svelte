<script lang="ts">
    import { toastFailure } from "../../utils/toast-failure.js";
    import { Button, CopyFeedback, Input, LinkButton, PageContainer } from "@runwisp/ui";
    import EntityDetailHeader from "../EntityDetailHeader.svelte";
    import FormFooter from "../FormFooter.svelte";
    import { Check, Copy } from "@lucide/svelte";
    import { requiresPermission } from "./utils.js";
    import type { Role } from "./utils.js";
    import type { MemberEditFields } from "./member-detail-state.js";
    import { toast } from "@runwisp/ui/utils/toast.svelte.js";
    import { can } from "@runwisp/station-common";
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
        onSave: (data: MemberEditFields) => Promise<{ inviteUrl?: string } | void>;
    }>();

    const canManage = $derived(can(userPermissions, "members.manage.invite"));
    const manageReason = requiresPermission("members.manage.invite");

    let inviteForm = $state<MemberEditFields>({
        name: "",
        email: "",
        roles: [],
        customPermissions: [],
        status: "invited",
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

    let emailError = $state<string>();
    // A member with no role and no permission couldn't do anything.
    const noAccess = $derived(
        inviteForm.roles.length === 0 && inviteForm.customPermissions.length === 0,
    );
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
              ? undefined
              : "Enter a valid email address, e.g. name@example.com";
        if (emailError) document.getElementById("invite-email")?.focus();
        if (emailError || noAccess) return;
        isInviteSaving = true;
        try {
            inviteUrl = (await onSave(inviteForm))?.inviteUrl ?? "";
            // A share link shows on the page; an email goes out of sight.
            if (!inviteUrl) toast.success(`Invitation sent to ${inviteForm.email}`);
        } catch (err) {
            toastFailure(err, "Failed to invite member");
        } finally {
            isInviteSaving = false;
        }
    }
</script>

<PageContainer class="space-y-5">
    <EntityDetailHeader
        title="Invite member"
        breadcrumbItems={[{ label: "Members", href: "/members" }, { label: "Invite member" }]}
    />

    {#if inviteUrl}
        <!-- Sent from the page's end; the link shows at its top. -->
        <section
            class="bg-surface-raised shadow-card max-w-4xl space-y-3 rounded-[3px] p-6"
            {@attach (el) => el.scrollIntoView({ block: "end" })}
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
    <section class="bg-surface-raised shadow-card max-w-4xl rounded-[3px] p-6">
        <!-- A form so Enter sends the invite, like the page's button. -->
        <form
            class="grid max-w-2xl grid-cols-1 gap-5 md:grid-cols-2"
            onsubmit={(e) => {
                e.preventDefault();
                if (canManage && !inviteUrl && !noAccess) handleInvite();
            }}
        >
            <Input
                label="Full name (optional)"
                bind:value={inviteForm.name}
                placeholder="e.g. John Doe"
                autocomplete="off"
                maxlength={128}
            />
            <Input
                label="Email"
                id="invite-email"
                bind:value={inviteForm.email}
                type="email"
                placeholder="john@example.com"
                bind:error={emailError}
            />
            <button type="submit" class="sr-only" tabindex="-1" aria-hidden="true"></button>
        </form>
    </section>

    <!-- Access & Roles -->
    <section class="bg-surface-raised shadow-card max-w-4xl rounded-[3px] p-6">
        <MemberAccessEditor
            bind:roles={inviteForm.roles}
            bind:customPermissions={inviteForm.customPermissions}
            {availableRoles}
            {licensed}
        />
    </section>

    <!-- Once the share link is shown the invite exists; a second send would duplicate it. -->
    {#if !inviteUrl}
        <FormFooter
            class="max-w-4xl"
            label="Send invitation"
            reason={!canManage ? manageReason : noAccess ? "Pick at least one role." : ""}
            loading={isInviteSaving}
            onclick={handleInvite}
        />
    {/if}
</PageContainer>
