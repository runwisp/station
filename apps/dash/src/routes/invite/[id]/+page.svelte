<script lang="ts">
    import type { Snippet } from "svelte";
    import { fade } from "svelte/transition";
    import { page } from "$app/state";
    import { goto } from "$app/navigation";
    import { Button, Card, Logo, Spinner } from "@runwisp/ui";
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
                if (getPendingInvite()?.token === t) void accept(t);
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
                ? 'bg-primary-soft text-primary-soft-text'
                : 'bg-warning-soft text-warning-soft-text'}"
        >
            <Icon size={24} />
        </div>
        <h2 class="text-xl font-semibold text-on-surface">{title}</h2>
    </div>
{/snippet}

{#snippet panel(icon: typeof MailOpen, tone: "primary" | "warning", title: string, body: Snippet)}
    <Card padding="lg" shadow="md">
        <div class="space-y-6">
            {@render header(icon, tone, title)}
            {@render body()}
        </div>
    </Card>
{/snippet}

{#snippet details(rows: [string, string][])}
    <dl class="space-y-2 rounded-md bg-surface p-4 text-sm">
        {#each rows as [label, value] (label)}
            <div class="flex justify-between gap-4">
                <dt class="shrink-0 text-on-surface-muted">{label}</dt>
                <dd class="truncate font-medium text-on-surface" title={value}>{value}</dd>
            </div>
        {/each}
    </dl>
{/snippet}

