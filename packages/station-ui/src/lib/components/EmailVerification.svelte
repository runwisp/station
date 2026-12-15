<script lang="ts">
    import { LoaderCircle } from "@lucide/svelte";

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
        {#if status === "loading"}
            <LoaderCircle size={32} class="text-on-surface-muted animate-spin" />
            <h2 class="text-on-surface text-xl font-semibold">Verifying your email</h2>
        {:else if status === "success"}
            <div class="space-y-2">
                <h2 class="text-on-surface text-xl font-semibold">Email verified</h2>
                <p class="text-on-surface-muted text-sm">Taking you to sign in…</p>
            </div>
        {:else if status === "error"}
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
