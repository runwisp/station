<script lang="ts">
    import { fade } from "svelte/transition";
    import { CircleCheck, CircleX, LoaderCircle } from "@lucide/svelte";

    import { Button, Card, Logo } from "@runwisp/ui";
    import Wordmark from "./Wordmark.svelte";

    interface Props {
        status: "loading" | "success" | "error";
        errorMessage?: string;
        onGoToLogin?: () => void | Promise<void>;
        class?: string;
    }

    let { status, errorMessage, onGoToLogin, class: className = "" }: Props = $props();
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

                    <!-- Status Icon -->
                    {#if status === "loading"}
                        <div class="relative">
                            <div class="bg-surface-sunken rounded-full p-4">
                                <LoaderCircle
                                    size={48}
                                    class="text-on-surface-muted animate-spin"
                                />
                            </div>
                        </div>
                        <div class="space-y-2">
                            <h2 class="text-on-surface text-xl font-semibold">
                                Verifying your email
                            </h2>
                            <p class="text-on-surface-muted text-sm">
                                Please wait while we verify your account...
                            </p>
                        </div>
                    {:else if status === "success"}
                        <div class="relative">
                            <div
                                class="bg-success absolute inset-0 animate-ping rounded-full opacity-20"
                            ></div>
                            <div class="bevel-success-soft-text relative rounded-full p-4">
                                <CircleCheck size={48} class="text-success-soft-text" />
                            </div>
                        </div>
                        <div class="space-y-2">
                            <h2 class="text-on-surface text-xl font-semibold">Email verified</h2>
                            <p class="text-on-surface-muted text-sm">Taking you to sign in…</p>
                        </div>
                    {:else if status === "error"}
                        <div class="relative">
                            <div class="bevel-danger-soft-text rounded-full p-4">
                                <CircleX size={48} class="text-danger-soft-text" />
                            </div>
                        </div>
                        <div class="space-y-2">
                            <h2 class="text-on-surface text-xl font-semibold">
                                Verification failed
                            </h2>
                            <p class="text-on-surface-muted text-sm">
                                {errorMessage || "The verification link is invalid or has expired."}
                            </p>
                        </div>
                    {/if}
                </div>

                {#if status === "error" && onGoToLogin}
                    <Button variant="primary" fullWidth onclick={onGoToLogin}>Go to sign in</Button>
                {/if}
            </div>
        </Card>
    </div>
</div>
