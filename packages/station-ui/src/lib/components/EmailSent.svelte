<script lang="ts">
    import { Button } from "@runwisp/ui";
    import AuthCard from "./AuthCard.svelte";

    interface Props {
        email: string;
        onBackToLogin?: () => void | Promise<void>;
        /** Mails a fresh link; shows a "Resend email" button. */
        onResend?: () => Promise<void>;
        class?: string;
    }

    let { email, onBackToLogin, onResend, class: className = "" }: Props = $props();

    let resendState = $state<"idle" | "sending" | "sent" | "failed">("idle");
    async function resend() {
        resendState = "sending";
        try {
            await onResend?.();
            resendState = "sent";
        } catch {
            resendState = "failed";
        }
    }
</script>

<AuthCard class={className}>
    {#snippet header()}
        <div class="space-y-2">
            <h2 class="text-on-surface text-xl font-semibold">Check your email</h2>
            <p class="text-on-surface-muted text-sm">We've sent a verification link to</p>
            <p class="text-on-surface font-medium">
                {email}
            </p>
        </div>
    {/snippet}

    <p class="text-on-surface-muted text-center text-sm">The link expires in 48 hours.</p>

    {#if onBackToLogin}
        <Button variant="secondary" fullWidth onclick={onBackToLogin}>Back to sign in</Button>
    {/if}

    <div class="text-on-surface-muted text-center text-xs">
        Didn't receive the email? Check your spam folder{#if onResend}, or
            <button
                type="button"
                class="text-primary font-medium hover:underline disabled:opacity-60"
                disabled={resendState === "sending" || resendState === "sent"}
                onclick={resend}>{resendState === "sent" ? "sent again" : "send it again"}</button
            >{#if resendState === "failed"}
                (that didn't work; try again in a minute){/if}.{:else}, or ask your Station
            administrator.{/if}
    </div>
</AuthCard>
