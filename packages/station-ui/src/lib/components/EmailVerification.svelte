<script lang="ts">
    import { CircleCheck, CircleX, LoaderCircle } from "@lucide/svelte";

    import { Button } from "@runwisp/ui";
    import AuthCard from "./AuthCard.svelte";

    interface Props {
        status: "loading" | "success" | "error";
        errorMessage?: string;
        onGoToLogin?: () => void | Promise<void>;
        class?: string;
    }

    let { status, errorMessage, onGoToLogin, class: className = "" }: Props = $props();
</script>

<AuthCard class={className}>
    {#snippet header()}
        <!-- Status Icon -->
        {#if status === "loading"}
            <div class="relative">
                <div class="bg-surface-sunken rounded-full p-4">
                    <LoaderCircle size={48} class="text-on-surface-muted animate-spin" />
                </div>
            </div>
            <div class="space-y-2">
                <h2 class="text-on-surface text-xl font-semibold">Verifying your email</h2>
                <p class="text-on-surface-muted text-sm">
                    Please wait while we verify your account...
                </p>
            </div>
        {:else if status === "success"}
            <div class="relative">
                <div class="bg-success absolute inset-0 animate-ping rounded-full opacity-20"></div>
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
                <h2 class="text-on-surface text-xl font-semibold">Verification failed</h2>
                <p class="text-on-surface-muted text-sm">
                    {errorMessage || "The verification link is invalid or has expired."}
                </p>
            </div>
        {/if}
    {/snippet}

    {#if status === "error" && onGoToLogin}
        <Button variant="primary" fullWidth onclick={onGoToLogin}>Go to sign in</Button>
    {/if}
</AuthCard>
