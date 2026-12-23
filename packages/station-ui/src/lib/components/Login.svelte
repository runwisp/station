<script lang="ts">
    import { KeyRound, Lock, Mail } from "@lucide/svelte";

    import { Button, Input, Alert } from "@runwisp/ui";
    import AuthCard from "./AuthCard.svelte";

    interface Props {
        busy?: boolean;
        error?: string;
        onLogin?: (email: string, password: string, code?: string) => void | Promise<void>;
        /** Ask for the two-factor code; onLogin then gets it with the email and
         *  password, which only this component holds meanwhile. */
        codeRequired?: boolean;
        onForgotPassword?: () => void | Promise<void>;
        onSignUp?: () => void | Promise<void>;
        emailPrefill?: string;
        subtitle?: string;
        /** Single sign-on provider label; the button shows with onSso. */
        ssoName?: string;
        onSso?: () => void | Promise<void>;
        /** False hides the email and password form (single sign-on only). */
        passwordLogin?: boolean;
    }

    let {
        busy = false,
        error,
        onLogin,
        codeRequired = $bindable(false),
        onForgotPassword,
        onSignUp,
        emailPrefill,
        subtitle,
        ssoName = "SSO",
        onSso,
        passwordLogin = true,
    }: Props = $props();

    let email = $state("");
    $effect(() => {
        if (emailPrefill && email.length === 0) email = emailPrefill;
    });
    let password = $state("");
    let code = $state("");
    let recovery = $state(false);
    const codeId = $props.id();

    // Simple validation
    const isFormValid = $derived(email.includes("@") && password.length > 0);

    function handleSubmit(e?: Event) {
        e?.preventDefault();
        if (isFormValid && onLogin && !busy) {
            onLogin(email, password);
        }
    }

    async function handleCode(e: SubmitEvent) {
        e.preventDefault();
        if (!code.trim() || busy) return;
        await onLogin?.(email, password, code);
        code = ""; // spent, or wrong
    }

    function switchCode() {
        recovery = !recovery;
        code = "";
        document.getElementById(codeId)?.focus();
    }

    function backToPassword() {
        codeRequired = false;
        recovery = false;
        code = "";
        password = "";
        error = undefined;
    }
</script>

<AuthCard {subtitle}>
    {#if error}
        <Alert variant="danger" title="Sign-in failed">
            {error}
        </Alert>
    {/if}

    {#if codeRequired}
        <form class="space-y-4" onsubmit={handleCode}>
            <div class="space-y-1">
                <!-- Not disabled while busy: that would drop focus after a wrong code. -->
                <Input
                    id={codeId}
                    label={recovery ? "Recovery code" : "Authenticator code"}
                    inputmode={recovery ? "text" : "numeric"}
                    autocomplete={recovery ? "off" : "one-time-code"}
                    autocapitalize="none"
                    spellcheck={false}
                    maxlength={64}
                    bind:value={code}
                    required
                    autofocus
                >
                    {#snippet leadingIcon()}<KeyRound size={18} />{/snippet}
                </Input>
                <div class="flex justify-end">
                    <button
                        type="button"
                        class="text-primary hover:text-primary-soft-text text-xs font-medium hover:underline"
                        onclick={switchCode}
                        disabled={busy}
                    >
                        {recovery ? "Use an authenticator code" : "Use a recovery code"}
                    </button>
                </div>
            </div>

            <Button variant="primary" fullWidth type="submit" disabled={busy} loading={busy}>
                Sign in
            </Button>
            <Button
                variant="ghost"
                fullWidth
                type="button"
                disabled={busy}
                onclick={backToPassword}
            >
                Back
            </Button>
        </form>
    {/if}

    {#if onSso && !codeRequired}
        <Button variant="secondary" fullWidth type="button" disabled={busy} onclick={onSso}>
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

    {#if passwordLogin && !codeRequired}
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

            <Button variant="primary" fullWidth type="submit" disabled={busy} loading={busy}>
                Sign in
            </Button>
        </form>
    {/if}

    {#if onSignUp && !codeRequired}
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
</AuthCard>
