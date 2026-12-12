<script lang="ts">
    import { ArrowRight, Mail } from "@lucide/svelte";

    import { Button, CodeBlock, Input, Alert, Link } from "@runwisp/ui";
    import AuthCard from "./AuthCard.svelte";

    interface Props {
        busy?: boolean;
        error?: string;
        success?: boolean;
        /** False shows how to reset from the server instead of the form. */
        emailEnabled?: boolean;
        onResetPassword?: (email: string) => void | Promise<void>;
        onLogin?: () => void | Promise<void>;
        class?: string;
    }

    let {
        busy = false,
        error,
        success = false,
        emailEnabled = true,
        onResetPassword,
        onLogin,
        class: className = "",
    }: Props = $props();

    let email = $state("");

    // Simple validation
    const isFormValid = $derived(email.includes("@"));

    // The compose install (docs/sign-in.md); systemd installs follow the docs link.
    const resetCommand = $derived(
        `docker compose exec station /station reset-password ${email.trim() || "you@example.com"}`,
    );

    function handleSubmit(e?: Event) {
        e?.preventDefault();
        if (isFormValid && onResetPassword && !busy) {
            onResetPassword(email);
        }
    }
</script>

<AuthCard class={className} subtitle="Reset your password">
    {#if !emailEnabled}
        <Alert variant="info" title="Email isn't set up on this server">
            So we can't send you a reset link. Whoever runs this RunWisp Station (that might be you)
            can reset your password from the server's command line.
        </Alert>

        <div class="space-y-3">
            <Input
                label="Your email"
                type="email"
                placeholder="you@example.com"
                autocomplete="email"
                bind:value={email}
                autofocus
            >
                {#snippet leadingIcon()}<Mail size={18} />{/snippet}
            </Input>
            <p class="text-on-surface-muted text-sm">
                Send them this command to run on the server:
            </p>
            <CodeBlock code={resetCommand} size="sm" class="text-left" />
            <p class="text-on-surface-muted text-sm">
                It prints a temporary password. Sign in with it, then pick a new one on your profile
                page.
                <Link href="/docs/sign-in#lost-password" external>More help</Link>
            </p>
        </div>
    {:else if success}
        <Alert variant="success" title="Check your email">
            If an account exists for <strong>{email}</strong>, we've sent it a reset link.
        </Alert>
    {:else}
        {#if error}
            <Alert variant="danger" title="Request failed">
                {error}
            </Alert>
        {/if}

        <form class="space-y-4" onsubmit={handleSubmit}>
            <Input
                label="Email"
                type="email"
                placeholder="you@example.com"
                autocomplete="email"
                bind:value={email}
                disabled={busy}
                required
                autofocus
            >
                {#snippet leadingIcon()}<Mail size={18} />{/snippet}
            </Input>

            <Button variant="primary" fullWidth type="submit" disabled={busy} loading={busy}>
                Send reset link
                <ArrowRight size={16} class="ml-2 opacity-60" />
            </Button>
        </form>
    {/if}

    {#if onLogin}
        <div class="text-on-surface-muted text-center text-sm">
            Remember your password?
            <button
                type="button"
                class="text-primary hover:text-primary-soft-text font-medium hover:underline"
                onclick={onLogin}
                disabled={busy}
            >
                Sign in
            </button>
        </div>
    {/if}
</AuthCard>
