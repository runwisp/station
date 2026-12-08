<script lang="ts">
    import type { Snippet } from "svelte";
    import { page } from "$app/state";
    import { goto } from "$app/navigation";
    import { Button, Logo, Spinner } from "@runwisp/ui";
    import { Wordmark } from "@runwisp/station-ui";
    import { MailOpen, MailX, UserX } from "@lucide/svelte";
    import { acceptInvite, logout } from "#lib/auth/session.js";
    import { errorMessage } from "#lib/api/errors.js";
    import { clearPendingInvite, getPendingInvite, setPendingInvite } from "#lib/pending-invite.js";
    import { untrack } from "svelte";
    import type { PageData } from "./$types";

    let { data }: { data: PageData } = $props();
    let user = $derived(data.user);
    let token = $derived(page.params.id ?? "");

    let invite = $derived(data.invite);
    let invalid = $derived(data.invalid);
    let failed = $derived(data.failed);
    let busy = $state(false);
    // A signed-in visitor who didn't come back here from login or signup asks
    // to join: any site can send a browser to an invite link, and joining an
    // org someone else named to look like yours puts the runners and tokens
    // you then create in theirs.
    let confirm = $state(false);

    let mismatch = $derived(!!user && !!invite && user.email.trim().toLowerCase() !== invite.email);
    let expires = $derived(
        invite
            ? new Date(invite.expiresAt).toLocaleString(undefined, {
                  weekday: "short",
                  day: "numeric",
                  month: "short",
                  hour: "2-digit",
                  minute: "2-digit",
                  timeZoneName: "short",
              })
            : "",
    );

    // Act on each loaded invitation once.
    $effect(() => {
        const info = data.invite;
        const dead = data.invalid;
        untrack(() => {
            const t = token;
            if (dead) clearPendingInvite();
            if (!info) return;
            if (!user) {
                // Login/signup send the user back here and prefill from this.
                setPendingInvite({
                    token: t,
                    email: info.email,
                    orgName: info.orgName,
                    name: info.name,
                });
            } else if (!mismatch) {
                if (getPendingInvite(t)) void accept(t);
                else confirm = true;
            }
        });
    });

    async function accept(t: string) {
        busy = true;
        try {
            await acceptInvite(t);
            clearPendingInvite();
            window.location.href = "/"; // Force reload so layout picks up the new active org.
        } catch (e: unknown) {
            failed = errorMessage(e, "Failed to accept the invitation.");
            busy = false;
        }
    }

    async function signOutAndContinue() {
        busy = true;
        try {
            await logout();
            window.location.reload(); // Reload so the layout drops the old session.
        } catch (e: unknown) {
            failed = errorMessage(e, "Failed to sign out.");
            busy = false;
        }
    }

    function continueToAuth() {
        const q = `?invite=${encodeURIComponent(token)}`;
        goto(invite?.hasAccount ? `/login${q}` : `/signup${q}`);
    }
</script>

{#snippet header(icon: typeof MailOpen, tone: "primary" | "warning", title: string)}
    {@const Icon = icon}
    <div class="flex flex-col items-center space-y-4 text-center">
        <div class="flex items-center gap-2">
            <Logo size="xl" />
            <h1><Wordmark class="text-2xl" /></h1>
        </div>
        <div
            class="flex h-12 w-12 items-center justify-center rounded-full {tone === 'primary'
                ? 'text-primary-soft-text bevel-primary'
                : 'text-warning-soft-text bevel-warning-soft-text'}"
        >
            <Icon size={24} />
        </div>
        <h2 class="text-xl font-semibold text-on-surface">{title}</h2>
    </div>
{/snippet}

{#snippet panel(icon: typeof MailOpen, tone: "primary" | "warning", title: string, body: Snippet)}
    <div class="rounded-[3px] frost p-8 shadow-float frost-raised">
        <div class="space-y-6">
            {@render header(icon, tone, title)}
            {@render body()}
        </div>
    </div>
{/snippet}

{#snippet details(rows: [string, string][])}
    <dl class="space-y-2 rounded-[3px] bg-surface p-4 text-sm">
        {#each rows as [label, value] (label)}
            <div class="flex justify-between gap-4">
                <dt class="shrink-0 text-on-surface-muted">{label}</dt>
                <dd class="truncate font-medium text-on-surface" title={value}>{value}</dd>
            </div>
        {/each}
    </dl>
{/snippet}

<div class="flex min-h-screen items-center justify-center p-6 auth-page">
    <div class="w-full max-w-md">
        {#if invalid}
            {#snippet body()}
                <p class="text-center text-sm text-on-surface-muted">
                    It has expired, was already accepted, or was withdrawn. Ask an admin of the
                    organization to send you a new one.
                </p>
                <Button variant="secondary" fullWidth onclick={() => goto("/")}>
                    {user ? "Go to dashboard" : "Sign in"}
                </Button>
            {/snippet}
            {@render panel(MailX, "warning", "This invitation can't be used", body)}
        {:else if failed}
            {#snippet body()}
                <p class="text-center text-sm text-on-surface-muted">{failed}</p>
                <Button variant="secondary" fullWidth onclick={() => window.location.reload()}>
                    Try again
                </Button>
            {/snippet}
            {@render panel(MailX, "warning", "Something went wrong", body)}
        {:else if invite && mismatch && user}
            {#snippet body()}
                <p class="text-center text-sm text-on-surface-muted">
                    The invitation to join <strong class="text-on-surface">{invite!.orgName}</strong
                    >
                    was sent to a different account. Sign out to accept it with the invited one.
                </p>
                {@render details([
                    ["Invited", invite!.email],
                    ["Signed in as", user!.email],
                ])}
                <div class="space-y-2">
                    <Button
                        variant="primary"
                        fullWidth
                        loading={busy}
                        disabled={busy}
                        onclick={signOutAndContinue}
                    >
                        Sign out and continue
                    </Button>
                    <Button variant="ghost" fullWidth disabled={busy} onclick={() => goto("/")}>
                        Stay signed in
                    </Button>
                </div>
            {/snippet}
            {@render panel(UserX, "warning", "This invitation is for someone else", body)}
        {:else if invite && user && confirm}
            {#snippet body()}
                <p class="text-center text-sm text-on-surface-muted">
                    {invite!.invitedBy ? `${invite!.invitedBy} invited you` : "You've been invited"} to
                    join
                    <strong class="text-on-surface">{invite!.orgName}</strong>{#if invite!.roleName}
                        as <strong class="text-on-surface">{invite!.roleName}</strong>{/if}.
                </p>
                {@render details([
                    ["Invited", invite!.email],
                    ["Expires", expires],
                ])}
                <div class="space-y-2">
                    <Button
                        variant="primary"
                        fullWidth
                        loading={busy}
                        disabled={busy}
                        onclick={() => accept(token)}
                    >
                        Accept invitation
                    </Button>
                    <Button
                        variant="ghost"
                        fullWidth
                        disabled={busy}
                        onclick={() => {
                            clearPendingInvite();
                            goto("/");
                        }}
                    >
                        Not now
                    </Button>
                </div>
            {/snippet}
            {@render panel(MailOpen, "primary", `Join ${invite.orgName}`, body)}
        {:else if invite && !user}
            {#snippet body()}
                <p class="text-center text-sm text-on-surface-muted">
                    {invite!.invitedBy ? `${invite!.invitedBy} invited you` : "You've been invited"} to
                    join
                    <strong class="text-on-surface">{invite!.orgName}</strong>{#if invite!.roleName}
                        as <strong class="text-on-surface">{invite!.roleName}</strong>{/if}.
                </p>
                {@render details([
                    ["Invited", invite!.email],
                    ["Expires", expires],
                ])}
                <Button variant="primary" fullWidth onclick={continueToAuth}>
                    {invite!.hasAccount ? "Sign in to accept" : "Create account to accept"}
                </Button>
            {/snippet}
            {@render panel(MailOpen, "primary", `Join ${invite.orgName}`, body)}
        {:else}
            <div class="flex items-center justify-center gap-3 text-on-surface-muted">
                <Spinner size="sm" />
                {invite ? `Joining ${invite.orgName}…` : "Loading invitation…"}
            </div>
        {/if}
    </div>
</div>
