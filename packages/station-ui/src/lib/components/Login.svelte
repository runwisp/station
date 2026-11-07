<script lang="ts">
    import { fade } from "svelte/transition";
    import { ArrowRight, KeyRound, Lock, Mail } from "@lucide/svelte";

    import { Button, Card, Input, Alert, Logo } from "@runwisp/ui";
    import Wordmark from "./Wordmark.svelte";

    interface Props {
        busy?: boolean;
        error?: string;
        onLogin?: (email: string, password: string) => void | Promise<void>;
        onForgotPassword?: () => void | Promise<void>;
        onSignUp?: () => void | Promise<void>;
        emailPrefill?: string;
        subtitle?: string;
        /** Single sign-on provider label; the button shows with onSso. */
        ssoName?: string;
        onSso?: () => void | Promise<void>;
        /** False hides the email and password form (single sign-on only). */
        passwordLogin?: boolean;
        class?: string;
    }

    let {
        busy = false,
        error,
        onLogin,
        onForgotPassword,
        onSignUp,
        emailPrefill,
        subtitle = "Sign in to your account",
        ssoName = "SSO",
        onSso,
        passwordLogin = true,
        class: className = "",
    }: Props = $props();

    let email = $state("");
    $effect(() => {
        if (emailPrefill && email.length === 0) email = emailPrefill;
    });
    let password = $state("");

    // Simple validation
    const isFormValid = $derived(email.includes("@") && password.length > 0);

    function handleSubmit(e?: Event) {
        e?.preventDefault();
        if (isFormValid && onLogin && !busy) {
            onLogin(email, password);
        }
    }
</script>

<div class="bg-surface flex min-h-screen items-center justify-center p-6 {className}">
    <div class="w-full max-w-md" in:fade={{ duration: 300, delay: 150 }}>
        <Card padding="lg" shadow="md">
            <div class="space-y-6">
                <div class="flex flex-col items-center space-y-2 text-center">
                    <div class="flex items-center gap-2">
                        <Logo size="xl" />
                        <h1><Wordmark class="text-2xl" /></h1>
                    </div>
                    <p class="text-on-surface-muted text-base">{subtitle}</p>
                </div>

                {#if error}
                    <Alert variant="danger" title="Sign-in failed">
                        {error}
                    </Alert>
                {/if}

                {#if onSso}
                    <Button
                        variant="secondary"
                        fullWidth
                        type="button"
                        disabled={busy}
                        onclick={onSso}
                    >
                        <KeyRound size={16} class="mr-2 opacity-60" />
                        Sign in with {ssoName}
                    </Button>
                    {#if passwordLogin}
                        <div class="text-on-surface-muted flex items-center gap-3 text-xs">
                            <span class="border-outline flex-1 border-t"></span>
                            or
                            <span class="border-outline flex-1 border-t"></span>
                        </div>
                    {/if}
                {/if}

                {#if passwordLogin}
                    <form class="space-y-4" onsubmit={handleSubmit}>
                        <Input
                            label="Email"
                            type="email"
                            autocomplete="email"
                            placeholder="you@example.com"
                            bind:value={email}
                            disabled={busy}
                            required
                            autofocus
                        >
                            {#snippet leadingIcon()}<Mail size={18} />{/snippet}
                        </Input>

                        <div class="space-y-1">
                            <Input
                                label="Password"
                                type="password"
                                autocomplete="current-password"
                                placeholder="••••••••"
                                bind:value={password}
                                disabled={busy}
                                required
                            >
                                {#snippet leadingIcon()}<Lock size={18} />{/snippet}
                            </Input>
                            {#if onForgotPassword}
                                <div class="flex justify-end">
                                    <button
                                        type="button"
                                        class="text-primary hover:text-primary-soft-text text-xs font-medium hover:underline"
                                        onclick={onForgotPassword}
                                        disabled={busy}
                                    >
                                        Forgot password?
                                    </button>
                                </div>
                            {/if}
                        </div>

                        <Button
                            variant="primary"
                            fullWidth
                            type="submit"
                            disabled={busy}
                            loading={busy}
                        >
                            Sign in
                            <ArrowRight size={16} class="ml-2 opacity-60" />
                        </Button>
                    </form>
                {/if}

                {#if onSignUp}
                    <div class="text-on-surface-muted text-center text-sm">
                        Don't have an account?
                        <button
                            type="button"
                            class="text-primary hover:text-primary-soft-text font-medium hover:underline"
                            onclick={onSignUp}
                            disabled={busy}
                        >
                            Sign up
                        </button>
                    </div>
                {/if}
            </div>
        </Card>
    </div>
</div>
