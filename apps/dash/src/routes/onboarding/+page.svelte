<script lang="ts">
    import { apiClient } from "#lib/api/client.js";
    import { ApiError, errorMessage, unwrap, unwrapVoid } from "#lib/api/errors.js";
    import { page } from "$app/state";
    import { logout, setActiveOrg } from "#lib/auth/session.js";
    import { Onboarding } from "@runwisp/station-ui";
    import { Button, ErrorState } from "@runwisp/ui";
    import type { PageData } from "./$types";

    let { data }: { data: PageData } = $props();
    let user = $derived(data.user);

    // ?create: the org menu's "Create organization" for users who have orgs.
    const createOnly = page.url.searchParams.has("create");
    // Set by signup for the station's very first account.
    const firstOwner = page.url.searchParams.get("welcome") === "owner";

    let busy = $state(false);
    let error = $state<string | undefined>(undefined);

    // Pending invites addressed to this account: join without the email link.
    let invites = $state<{ id: string; orgId: string; orgName: string }[]>([]);
    // ponytail: first 200 only; page them if someone really holds more pending invites.
    async function loadInvites() {
        const res = unwrap(
            await apiClient.GET("/api/v1/me/invites", { params: { query: { limit: 200 } } }),
        );
        invites = res.invites ?? [];
    }

    async function handleAcceptInvite(inviteId: string) {
        busy = true;
        error = undefined;
        try {
            unwrap(
                await apiClient.POST("/api/v1/me/invites/{inviteId}/accept", {
                    params: { path: { inviteId } },
                }),
            );
            window.location.href = "/";
        } catch (e: unknown) {
            error = e instanceof ApiError ? e.detail : "An error occurred";
            busy = false;
        }
    }

    async function handleDeclineInvite(inviteId: string) {
        busy = true;
        error = undefined;
        try {
            unwrapVoid(
                await apiClient.DELETE("/api/v1/me/invites/{inviteId}", {
                    params: { path: { inviteId } },
                }),
            );
            invites = invites.filter((i) => i.id !== inviteId);
        } catch (e: unknown) {
            error = e instanceof ApiError ? e.detail : "An error occurred";
        } finally {
            busy = false;
        }
    }

    async function handleContinueToOrg(orgId: string) {
        busy = true;
        error = undefined;
        try {
            await setActiveOrg(orgId);
            window.location.href = "/";
        } catch (e: unknown) {
            error = e instanceof ApiError ? e.detail : "An error occurred";
        } finally {
            busy = false;
        }
    }

    async function handleCreateOrg(input: { name: string }) {
        busy = true;
        error = undefined;
        try {
            unwrap(await apiClient.POST("/api/v1/orgs", { body: { name: input.name } }));
            window.location.href = "/";
        } catch (e: unknown) {
            error = e instanceof ApiError ? e.detail : "An error occurred";
        } finally {
            busy = false;
        }
    }

    async function handleSignOut() {
        try {
            await logout();
            window.location.href = "/";
        } catch (e) {
            console.error(e);
            error = "Sign out failed. Please try again.";
        }
    }

    // One page of the user's orgs; the picker searches for the rest.
    let organizations = $state<{ id: string; name: string }[]>([]);
    let organizationCount = $state(0);
    let orgsLoaded = $state(false);
    let orgSeq = 0;
    let orgTimer: ReturnType<typeof setTimeout> | undefined;
    async function loadOrgs(q = "") {
        const seq = ++orgSeq;
        const res = unwrap(
            await apiClient.GET("/api/v1/me/orgs", {
                params: { query: { q: q.trim() || undefined, limit: 20 } },
            }),
        );
        if (seq !== orgSeq) return;
        organizations = res.orgs;
        if (!q.trim()) organizationCount = res.total ?? res.orgs.length;
    }

    // Without the orgs and invites there is nothing to choose from, so a
    // failure shows an error with Retry rather than a blank page.
    let loadError = $state<string | undefined>(undefined);
    let retrying = $state(false);
    async function load() {
        retrying = true;
        try {
            await Promise.all([loadOrgs(), loadInvites()]);
            loadError = undefined;
            orgsLoaded = true;
        } catch (e: unknown) {
            loadError = errorMessage(e, "Couldn't load your organizations and invitations.");
        } finally {
            retrying = false;
        }
    }
    load();
    function searchOrgs(q: string) {
        clearTimeout(orgTimer);
        // A failed search keeps the last results.
        orgTimer = setTimeout(() => loadOrgs(q).catch(() => {}), 150);
    }

    const authUser = $derived(user ? { email: user.email, name: user.name } : undefined);
</script>

{#if orgsLoaded}
    <Onboarding
        user={authUser}
        {organizations}
        {organizationCount}
        onSearchOrgs={searchOrgs}
        {invites}
        {busy}
        {error}
        autoContinueSingleOrg={true}
        {createOnly}
        {firstOwner}
        onContinueToOrg={handleContinueToOrg}
        onCreateOrg={handleCreateOrg}
        onAcceptInvite={handleAcceptInvite}
        onDeclineInvite={handleDeclineInvite}
        onSignOut={handleSignOut}
        onCancel={createOnly ? () => history.back() : undefined}
    />
{:else if loadError}
    <div class="flex min-h-screen items-center justify-center p-6">
        <ErrorState
            title="Couldn't load your organizations"
            message={error ?? loadError}
            onRetry={load}
            {retrying}
        >
            {#snippet actions()}
                <Button variant="ghost" onclick={handleSignOut}>Sign out</Button>
            {/snippet}
        </ErrorState>
    </div>
{/if}
