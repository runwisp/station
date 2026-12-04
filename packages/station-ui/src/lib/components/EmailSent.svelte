<script lang="ts">
    import { fade } from "svelte/transition";
    import { Mail, ArrowRight } from "@lucide/svelte";

    import { Button, Card, Logo } from "@runwisp/ui";
    import Wordmark from "./Wordmark.svelte";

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

<div class="bg-surface flex min-h-screen items-center justify-center p-6 {className}">
    <div class="w-full max-w-md" in:fade={{ duration: 300, delay: 150 }}>
        <Card padding="lg" shadow="md">
            <div class="space-y-6">
                <!-- Header -->
                <div class="flex flex-col items-center space-y-4 text-center">
                    <div class="flex items-center gap-2">
                        <Logo size="xl" />
                        <h1><Wordmark class="text-2xl" /></h1>
                    </div>

                    <!-- Email Icon with Animation -->
                    <div class="relative">
                        <div
                            class="bg-primary absolute inset-0 animate-ping rounded-full opacity-20"
                        ></div>
                        <div class="bevel-primary relative rounded-full p-4">
                            <Mail size={48} class="text-primary" />
                        </div>
                    </div>

                    <div class="space-y-2">
                        <h2 class="text-on-surface text-xl font-semibold">Check your email</h2>
                        <p class="text-on-surface-muted text-sm">
                            We've sent a verification link to
                        </p>
                        <p class="text-on-surface font-medium">
                            {email}
                        </p>
                    </div>
                </div>

                <div class="bg-surface rounded-[3px] p-4">
                    <p class="text-on-surface-muted text-sm">
                        Click the link in the email to verify your account and get started. The link
                        expires in 48 hours.
                    </p>
                </div>

                {#if onBackToLogin}
                    <Button variant="secondary" fullWidth onclick={onBackToLogin}>
                        Back to sign in
                        <ArrowRight size={16} class="ml-2 opacity-60" />
                    </Button>
                {/if}

                <div class="text-on-surface-muted text-center text-xs">
                    Didn't receive the email? Check your spam folder{#if onResend}, or
                        <button
                            type="button"
                            class="text-primary font-medium hover:underline disabled:opacity-60"
                            disabled={resendState === "sending" || resendState === "sent"}
                            onclick={resend}
                            >{resendState === "sent" ? "sent again" : "send it again"}</button
                        >{#if resendState === "failed"}
                            (that didn't work; try again in a minute){/if}.{:else}, or ask your
                        Station administrator.{/if}
                </div>
            </div>
        </Card>
    </div>
</div>
