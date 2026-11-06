<script lang="ts">
    import { errorMessage } from "#lib/api/errors.js";
    import { resetPassword } from "#lib/auth/session.js";
    import { afterNavigate, goto } from "$app/navigation";

    import { Card, Input, Button, Logo, Alert } from "@runwisp/ui";
    import { Wordmark } from "@runwisp/station-ui";
    import { fade } from "svelte/transition";
    import { page } from "$app/state";
    import { Lock, ArrowRight } from "@lucide/svelte";

    let error = $state<string | undefined>(undefined);
    let busy = $state(false);
    let success = $state(false);
    let password = $state("");
    let confirmPassword = $state("");
    // Shown on the confirm field, not in the banner that offers a new link.
    let mismatch = $state(false);

    // Capture the single-use credentials once, then strip them from the URL so
    // the reset token never lingers in browser history or a shared/bookmarked
    // link. afterNavigate, not onMount: SvelteKit's replaceState throws if
    // called before the router has initialized on a fresh page load.
    let token = $state<string | null>(null);
    let email = $state<string | null>(null);

    afterNavigate(({ shallow, type }) => {
        if (shallow && type === "goto") return;

        token = page.url.searchParams.get("token");
        email = page.url.searchParams.get("email");
        if (!token || !email) error = "This reset link is invalid or incomplete.";
        if (page.url.search)
            goto(page.url.pathname, { shallow: true, replace: true, state: page.state });
    });

    async function handleResetPassword() {
        if (password !== confirmPassword) {
            mismatch = true;
            return;
        }
        mismatch = false;

        if (!token || !email) {
            error = "Invalid or missing reset link";
            return;
        }

        busy = true;
        error = undefined;
        try {
            await resetPassword(email, token, password);
            success = true;
            setTimeout(() => {
                goto("/login");
            }, 2000);
        } catch (e: unknown) {
            error = errorMessage(e, "Failed to reset password. Please try again later.");
        } finally {
            busy = false;
        }
    }
</script>

<div class="flex min-h-screen items-center justify-center bg-surface p-6">
    <div class="w-full max-w-md" in:fade={{ duration: 300, delay: 150 }}>
        <Card padding="lg" shadow="md">
            <div class="space-y-6">
                <!-- Header -->
                <div class="flex flex-col items-center space-y-2 text-center">
                    <div class="flex items-center gap-2">
                        <Logo size="xl" />
                        <h1><Wordmark class="text-2xl" /></h1>
                    </div>
                    <p class="text-base text-on-surface-muted">Set new password</p>
                </div>

                {#if success}
                    <Alert variant="success" title="Success">
                        Password reset. Taking you to sign in…
                    </Alert>
                {:else}
                    {#if error}
                        <Alert variant="danger" title="Couldn't reset your password">
                            {error}
                            <a href="/forgot-password" class="font-medium underline"
                                >Request a new link</a
                            >
                        </Alert>
                    {/if}

                    <form
                        class="space-y-4"
                        onsubmit={(e) => {
                            e.preventDefault();
                            handleResetPassword();
                        }}
                    >
                        <Input
                            label="New password"
                            type="password"
                            placeholder="••••••••"
                            hint="8 to 72 characters."
                            autocomplete="new-password"
                            bind:value={password}
                            disabled={busy}
                            required
                            minlength={8}
                            maxlength={72}
                        >
                            {#snippet leadingIcon()}<Lock size={18} />{/snippet}
                        </Input>
                        <Input
                            label="Confirm password"
                            type="password"
                            placeholder="••••••••"
                            autocomplete="new-password"
                            bind:value={confirmPassword}
                            disabled={busy}
                            required
                            error={mismatch ? "Passwords don't match." : undefined}
                            oninput={() => (mismatch = false)}
                        >
                            {#snippet leadingIcon()}<Lock size={18} />{/snippet}
                        </Input>

                        <Button
                            variant="primary"
                            fullWidth
                            type="submit"
                            disabled={busy || !password}
                            loading={busy}
                        >
                            Reset password
                            <ArrowRight size={16} class="ml-2 opacity-60" />
                        </Button>
                    </form>
                {/if}
            </div>
        </Card>
    </div>
</div>
