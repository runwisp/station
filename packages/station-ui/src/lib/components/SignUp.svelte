<script lang="ts">
    import { fade } from "svelte/transition";
    import { ArrowRight, KeyRound, Lock, Mail, User } from "@lucide/svelte";

    import { Button, Card, Input, Alert, Logo } from "@runwisp/ui";
    import Wordmark from "./Wordmark.svelte";

    interface Props {
        busy?: boolean;
        error?: string;
        onSignUp?: (name: string, email: string, password: string) => void | Promise<void>;
        onLogin?: () => void | Promise<void>;
        emailPrefill?: string;
        emailLocked?: boolean;
        /** Fills an empty name field, e.g. with the name an invite was sent to. */
        namePrefill?: string;
        subtitle?: string;
        /** Single sign-on provider label; the button shows with onSso. */
        ssoName?: string;
        onSso?: () => void | Promise<void>;
        /** False hides the password signup form (single sign-on only). */
        passwordSignup?: boolean;
        class?: string;
    }

    let {
        busy = false,
        error,
        onSignUp,
        onLogin,
        class: className = "",
        emailPrefill,
        emailLocked = false,
        namePrefill,
        subtitle = "Create your account",
        ssoName = "SSO",
        onSso,
        passwordSignup = true,
    }: Props = $props();

    let name = $state("");
    let email = $state("");
    let password = $state("");

    $effect(() => {
        if (namePrefill && name.length === 0) name = namePrefill;
    });

    $effect(() => {
        if (!emailPrefill) return;
        if (emailLocked || email.length === 0) {
            email = emailPrefill;
        }
    });

    const isFormValid = $derived(name.length > 0 && email.includes("@") && password.length >= 8);

    function handleSubmit(e?: Event) {
        e?.preventDefault();
        if (isFormValid && onSignUp && !busy) {
            onSignUp(name, email, password);
        }
    }
</script>

<div class="bg-surface flex min-h-screen items-center justify-center p-6 {className}">
    <div class="w-full max-w-md" in:fade={{ duration: 300, delay: 150 }}>
        <Card padding="lg" shadow="md">
            <div class="space-y-6">
                <!-- Header -->
                <div class="flex flex-col items-center space-y-2 text-center">
                    <div class="flex items-center gap-2">
                        <Logo size="xl" />
                        <h1><Wordmark class="text-2xl" /></h1>
                    </div>
                    <p class="text-on-surface-muted text-base">{subtitle}</p>
                </div>

                {#if error}
                    <Alert variant="danger" title="Sign up failed">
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
                        Continue with {ssoName}
                    </Button>
                    {#if passwordSignup}
                        <div class="text-on-surface-muted flex items-center gap-3 text-xs">
                            <span class="border-outline flex-1 border-t"></span>
                            or
                            <span class="border-outline flex-1 border-t"></span>
                        </div>
                    {/if}
                {/if}

                {#if passwordSignup}
                    <form class="space-y-4" onsubmit={handleSubmit}>
                        <Input
                            label="Full name"
                            placeholder="Jane Doe"
                            autocomplete="name"
                            bind:value={name}
                            disabled={busy}
                            required
                            autofocus
                        >
                            {#snippet leadingIcon()}<User size={18} />{/snippet}
                        </Input>

                        <Input
                            label="Email"
                            type="email"
                            autocomplete="email"
                            placeholder="you@example.com"
                            bind:value={email}
                            disabled={busy || emailLocked}
                            required
                        >
                            {#snippet leadingIcon()}<Mail size={18} />{/snippet}
                        </Input>

                        <Input
                            label="Password"
                            type="password"
                            autocomplete="new-password"
                            placeholder="••••••••"
                            hint="8 to 72 characters."
                            bind:value={password}
                            disabled={busy}
                            required
                            minlength={8}
                            maxlength={72}
                        >
                            {#snippet leadingIcon()}<Lock size={18} />{/snippet}
                        </Input>

                        <Button
                            variant="primary"
                            fullWidth
                            type="submit"
                            disabled={busy}
                            loading={busy}
                        >
                            Sign up
                            <ArrowRight size={16} class="ml-2 opacity-60" />
                        </Button>
                    </form>
                {/if}

                {#if onLogin}
                    <div class="text-on-surface-muted text-center text-sm">
                        Already have an account?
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
            </div>
        </Card>
    </div>
</div>
