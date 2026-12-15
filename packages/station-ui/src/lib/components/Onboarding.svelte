<script lang="ts">
    import { BuildingComplex, Check, Mail, Plus, X } from "@lucide/svelte";

    import { Alert, AlertDialog, Avatar, Button, Input, Select } from "@runwisp/ui";
    import AuthCard from "./AuthCard.svelte";

    export interface OnboardingUser {
        name?: string;
        email?: string;
    }

    export interface OnboardingOrganization {
        id: string;
        name: string;
        memberCount?: number;
    }

    export interface OnboardingInvite {
        id: string;
        orgId: string;
        orgName: string;
        role?: string;
        inviterName?: string;
        inviterEmail?: string;
    }

    interface Props {
        user?: OnboardingUser;
        /** One page of the user's orgs (the first, or the latest search's). */
        organizations?: OnboardingOrganization[];
        /** How many orgs the user has in all; defaults to organizations.length. */
        organizationCount?: number;
        /** Searches the orgs; the host answers by replacing organizations. */
        onSearchOrgs?: (query: string) => void;
        invites?: OnboardingInvite[];

        busy?: boolean;
        error?: string;

        autoContinueSingleOrg?: boolean;
        /** Show the create form even when the user already has organizations. */
        createOnly?: boolean;
        /** The station's very first account: it creates the first org, nobody invites it. */
        firstOwner?: boolean;

        onContinueToOrg?: (orgId: string) => void | Promise<void>;
        onCreateOrg?: (data: { name: string }) => void | Promise<void>;
        onAcceptInvite?: (inviteId: string) => void | Promise<void>;
        onDeclineInvite?: (inviteId: string) => void | Promise<void>;
        onSignOut?: () => void | Promise<void>;
        onCancel?: () => void;

        class?: string;
    }

    function formatInviteSubtitle(invite: OnboardingInvite): string {
        const parts: string[] = [];
        if (invite.role) parts.push(invite.role);
        if (invite.inviterName) parts.push(`Invited by ${invite.inviterName}`);
        else if (invite.inviterEmail) parts.push(`Invited by ${invite.inviterEmail}`);
        return parts.join(" • ");
    }

    let {
        user,
        organizations = [],
        organizationCount,
        onSearchOrgs,
        invites = [],
        busy = false,
        error,
        autoContinueSingleOrg = false,
        createOnly = false,
        firstOwner = false,
        onContinueToOrg,
        onCreateOrg,
        onAcceptInvite,
        onDeclineInvite,
        onSignOut,
        onCancel,
        class: className = "",
    }: Props = $props();

    let selectedOrgId = $state("");
    let orgName = $state("");
    // Declining can't be undone from here, so it asks first.
    let declining = $state<OnboardingInvite | undefined>(undefined);
    // Titles the error alert with what the last action was.
    let failed = $state("Couldn't open the organization");
    let declineOpen = $state(false);

    const hasInvites = $derived(invites.length > 0);
    const orgCount = $derived(organizationCount ?? organizations.length);
    const hasOrganizations = $derived(orgCount > 0);
    const singleOrg = $derived(orgCount === 1 ? organizations[0] : undefined);

    $effect(() => {
        if (!selectedOrgId && singleOrg) {
            selectedOrgId = singleOrg.id;
        }
    });

    $effect(() => {
        if (
            autoContinueSingleOrg &&
            !createOnly &&
            !hasInvites &&
            singleOrg &&
            onContinueToOrg &&
            !busy &&
            user?.name
        ) {
            failed = "Couldn't open the organization";
            onContinueToOrg(singleOrg.id);
        }
    });

    function handleContinueOrg() {
        if (!selectedOrgId || !onContinueToOrg) return;
        failed = "Couldn't open the organization";
        onContinueToOrg(selectedOrgId);
    }

    function handleOrgChange(val: unknown) {
        selectedOrgId = val as string;
    }

    function submitCreateOrg() {
        if (!onCreateOrg) return;

        const name = orgName.trim();
        if (!name) return;
        failed = "Couldn't create the organization";
        onCreateOrg({ name });
    }
</script>

<AuthCard class={className} brand={false}>
    <!-- Header -->
    <div class="space-y-2">
        <div class="flex items-center gap-3">
            <div
                class="bg-primary text-on-primary flex h-10 w-10 items-center justify-center rounded-[3px]"
            >
                <BuildingComplex size={20} />
            </div>
            <h1 class="text-on-surface min-w-0 truncate text-lg font-semibold">
                Welcome{user?.name ? `, ${user?.name}` : ""}
            </h1>
        </div>

        {#if user?.email}
            <div class="text-on-surface-muted flex items-center gap-2 text-sm">
                <Mail size={16} class="text-on-surface-faint" />
                <span class="truncate">{user.email}</span>
            </div>
        {/if}
    </div>

    {#if error}
        <Alert variant="danger" title={failed}>
            {error}
        </Alert>
    {/if}

    <!-- Invites -->
    {#if hasInvites}
        <div class="space-y-3">
            <h2 class="text-on-surface text-sm font-semibold">Invitations</h2>

            <div class="space-y-2">
                {#each invites as invite (invite.id)}
                    <div
                        class="border-outline bg-surface-raised hover:border-outline-hover rounded-[3px] border p-3"
                    >
                        <div class="flex items-start gap-3">
                            <Avatar name={invite.orgName} size="sm" />
                            <div class="min-w-0 flex-1">
                                <p class="text-on-surface truncate text-sm font-medium">
                                    {invite.orgName}
                                </p>
                                {#if formatInviteSubtitle(invite)}
                                    <p class="text-on-surface-muted truncate text-xs">
                                        {formatInviteSubtitle(invite)}
                                    </p>
                                {/if}
                            </div>
                        </div>

                        <div class="mt-3 flex items-center gap-2">
                            <Button
                                variant="secondary"
                                size="sm"
                                disabled={busy || !onAcceptInvite}
                                onclick={() => {
                                    failed = "Couldn't accept the invitation";
                                    onAcceptInvite?.(invite.id);
                                }}
                            >
                                {#snippet icon()}<Check size={16} />{/snippet}
                                Accept
                            </Button>
                            <Button
                                variant="secondary"
                                size="sm"
                                disabled={busy || !onDeclineInvite}
                                onclick={() => {
                                    declining = invite;
                                    declineOpen = true;
                                }}
                            >
                                {#snippet icon()}<X size={16} />{/snippet}
                                Decline
                            </Button>
                        </div>
                    </div>
                {/each}
            </div>
        </div>
    {/if}

    <!-- Org selection / create -->
    {#if hasOrganizations && !createOnly}
        <div class="space-y-4">
            <h2 class="text-on-surface text-sm font-semibold">Choose an organization</h2>

            {#if singleOrg}
                <div class="border-outline bg-surface-raised rounded-[3px] border p-4">
                    <div class="flex items-center gap-3">
                        <Avatar name={singleOrg.name} size="md" />
                        <div class="min-w-0 flex-1">
                            <p class="text-on-surface truncate text-sm font-medium">
                                {singleOrg.name}
                            </p>
                        </div>
                        <div class="text-primary">
                            <Check size={20} />
                        </div>
                    </div>
                </div>
            {:else}
                <Select
                    label="Organization"
                    placeholder="Select an organization"
                    options={organizations.map((org) => ({
                        value: org.id,
                        label: org.name,
                    }))}
                    value={selectedOrgId}
                    onchange={handleOrgChange}
                    searchable={!!onSearchOrgs}
                    onsearch={onSearchOrgs}
                    disabled={busy}
                />
            {/if}

            <Button
                variant="primary"
                fullWidth
                disabled={busy || !onContinueToOrg || !selectedOrgId}
                loading={busy}
                onclick={handleContinueOrg}
            >
                Continue
            </Button>
        </div>
    {:else}
        <div class="space-y-4">
            <h2 class="text-on-surface text-sm font-semibold">
                {hasOrganizations ? "Create an organization" : "Create your organization"}
            </h2>

            <form
                class="space-y-4"
                onsubmit={(e) => {
                    e.preventDefault();
                    submitCreateOrg();
                }}
            >
                <Input
                    label="Organization name"
                    placeholder="Acme Inc"
                    maxlength={128}
                    bind:value={orgName}
                    disabled={busy}
                />
                <Button
                    type="submit"
                    variant="primary"
                    fullWidth
                    disabled={busy || !onCreateOrg || !orgName.trim()}
                    loading={busy}
                >
                    {#snippet icon()}<Plus size={16} />{/snippet}
                    Create organization
                </Button>
            </form>
        </div>
    {/if}

    {#if onCancel}
        <Button variant="ghost" fullWidth disabled={busy} onclick={onCancel}>Cancel</Button>
    {:else if onSignOut}
        <div class="pt-1">
            <Button variant="ghost" fullWidth disabled={busy} onclick={() => onSignOut?.()}
                >Sign out</Button
            >
        </div>
    {/if}
</AuthCard>

<AlertDialog
    bind:open={declineOpen}
    title="Decline the invitation to {declining?.orgName}?"
    description="You'll need a new invite to join."
    confirmLabel="Decline"
    onConfirm={() => {
        failed = "Couldn't decline the invitation";
        return onDeclineInvite?.(declining!.id);
    }}
/>
