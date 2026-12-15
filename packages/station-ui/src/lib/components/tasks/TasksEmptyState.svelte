<script lang="ts">
    import { Button, EmptyState, LinkButton } from "@runwisp/ui";
    import { Plus } from "@lucide/svelte";

    interface Props {
        /** False when the org has no runner yet: say to connect one. */
        hasRunners: boolean;
        canConnectRunner: boolean;
        onCreate?: () => void;
    }

    let { hasRunners, canConnectRunner, onCreate }: Props = $props();
</script>

{#if !hasRunners}
    <EmptyState title="Connect a runner first">
        {#snippet actions()}
            {#if canConnectRunner}
                <LinkButton variant="primary" href="/runners/connect">Connect runner</LinkButton>
            {/if}
        {/snippet}
    </EmptyState>
{:else}
    <EmptyState title="No tasks yet">
        {#snippet actions()}
            {#if onCreate}
                <Button variant="primary" onclick={onCreate}>
                    {#snippet icon()}<Plus size={16} />{/snippet}
                    New task
                </Button>
            {/if}
        {/snippet}
    </EmptyState>
{/if}
