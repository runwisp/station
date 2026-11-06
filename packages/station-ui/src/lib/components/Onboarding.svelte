<script lang="ts">
    import { fade } from "svelte/transition";
    import { BuildingComplex, Check, Mail, Plus, X } from "@lucide/svelte";

    import { Alert, Avatar, Button, Card, Input, Select } from "@runwisp/ui";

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
            onContinueToOrg(singleOrg.id);
        }
    });

    function handleContinueOrg() {
        if (!selectedOrgId || !onContinueToOrg) return;
        onContinueToOrg(selectedOrgId);
    }

    function handleOrgChange(val: unknown) {
        selectedOrgId = val as string;
    }

    function submitCreateOrg() {
        if (!onCreateOrg) return;

        const name = orgName.trim();
        if (!name) return;
        onCreateOrg({ name });
    }
</script>

<div class="bg-surface flex min-h-screen items-center justify-center p-6 {className}">
    <div class="w-full max-w-md">
        <div in:fade={{ duration: 300, delay: 150 }} out:fade={{ duration: 150 }}>
            <Card padding="lg" shadow="md">
                <div class="space-y-6">
                    <!-- Header -->
                    <div class="space-y-2">
                        <div class="flex items-center gap-3">
                            <div
                                class="bg-primary text-on-primary flex h-10 w-10 items-center justify-center rounded-md shadow-sm"
                            >
                                <BuildingComplex size={20} />
                            </div>
                            <div class="min-w-0">
                                <h1 class="text-on-surface truncate text-lg font-semibold">
                                    Welcome{user?.name ? `, ${user?.name}` : ""}
                                </h1>
                                <p class="text-on-surface-muted text-sm">
                                    {firstOwner
                                        ? "Your station is ready. One step left."
                                        : "Finish setting up your organization."}
                                </p>
                            </div>
                        </div>

                        {#if user?.email}
                            <div class="text-on-surface-muted flex items-center gap-2 text-sm">
                                <Mail size={16} class="text-on-surface-faint" />
                                <span class="truncate">{user.email}</span>
                            </div>
                        {/if}
                    </div>

                    {#if error}
                        <Alert variant="danger" title="Something went wrong">
                            {error}
                        </Alert>
                    {/if}

                    <!-- Invites -->
                    {#if hasInvites}
                        <div class="space-y-3">
                            <div class="flex items-center justify-between">
                                <h2 class="text-on-surface text-sm font-semibold">Invitations</h2>
                                <p class="text-on-surface-muted text-xs">Optional</p>
                            </div>

                            <div class="space-y-2">
                                {#each invites as invite (invite.id)}
                                    <div
                                        class="border-outline bg-surface-raised hover:border-outline-hover rounded-md border p-3 shadow-sm transition-all"
                                    >
                                        <div class="flex items-start gap-3">
                                            <Avatar name={invite.orgName} size="sm" />
                                            <div class="min-w-0 flex-1">
                                                <p
                                                    class="text-on-surface truncate text-sm font-medium"
                                                >
                                                    {invite.orgName}
                                                </p>
                                                {#if formatInviteSubtitle(invite)}
                                                    <p
                                                        class="text-on-surface-muted truncate text-xs"
                                                    >
                                                        {formatInviteSubtitle(invite)}
                                                    </p>
                                                {/if}
                                            </div>
                                        </div>

                                        <div class="mt-3 flex items-center gap-2">
                                            <Button
                                                variant="success"
                                                size="sm"
                                                disabled={busy || !onAcceptInvite}
                                                onclick={() => onAcceptInvite?.(invite.id)}
                                            >
                                                {#snippet icon()}<Check size={16} />{/snippet}
                                                Accept
                                            </Button>
                                            <Button
                                                variant="secondary"
                                                size="sm"
                                                disabled={busy || !onDeclineInvite}
                                                onclick={() => onDeclineInvite?.(invite.id)}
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

