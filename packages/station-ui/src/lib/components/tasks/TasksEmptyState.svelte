<script lang="ts">
    import { Button, EmptyState, LinkButton } from "@runwisp/ui";
    import { Plus, Server, Zap } from "@lucide/svelte";

    interface Props {
        /** False when the org has no runner yet: say to connect one. */
        hasRunners: boolean;
        canConnectRunner: boolean;
        onCreate?: () => void;
    }

    let { hasRunners, canConnectRunner, onCreate }: Props = $props();
</script>

{#if !hasRunners}
    <EmptyState
        icon={Server}
        title="Connect a runner first"
        description="Tasks run on a runner: the RunWisp daemon on one of your machines. Connect one, then create your first task."
    >
        {#snippet actions()}
            {#if canConnectRunner}
                <LinkButton variant="primary" href="/runners/connect">Connect runner</LinkButton>
            {/if}
        {/snippet}
    </EmptyState>
{:else}
    <EmptyState
        icon={Zap}
        title="No tasks yet"
        description="A task is a script your runner executes, on demand or on a schedule."
    >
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
