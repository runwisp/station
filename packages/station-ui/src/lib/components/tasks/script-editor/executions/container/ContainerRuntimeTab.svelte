<script lang="ts">
    import { ChevronDown, ChevronRight, Variable, HardDrive, Network } from "@lucide/svelte";
    import KeyValueCollection from "../../KeyValueCollection.svelte";
    import ContainerVolumes from "./ContainerVolumes.svelte";
    import ContainerPorts from "./ContainerPorts.svelte";
    import type { KeyValue } from "../../KeyValueCollection.svelte";
    import type { VolumeMount, PortMapping } from "../../container/types.js";

    interface Props {
        env: KeyValue[];
        volumes: VolumeMount[];
        ports: PortMapping[];
        readonly?: boolean;
    }

    let {
        env = $bindable(),
        volumes = $bindable(),
        ports = $bindable(),
        readonly = false,
    }: Props = $props();

    let envExpanded = $state(true);
    let volumesExpanded = $state(false);
    let portsExpanded = $state(false);

    // Auto-expand sections that have data
    $effect(() => {
        if (volumes.length > 0) volumesExpanded = true;
        if (ports.length > 0) portsExpanded = true;
    });
</script>

<div class="space-y-3">
    <!-- Env Vars section -->
    <div class="border-outline bg-surface-raised overflow-hidden rounded-md border shadow-sm">
        <button
            type="button"
            class="hover:bg-surface-sunken flex w-full items-center justify-between px-4 py-3 text-left transition-colors"
            onclick={() => (envExpanded = !envExpanded)}
        >
            <div class="flex items-center gap-2">
                {#if envExpanded}
                    <ChevronDown size={14} class="text-on-surface-faint" />
                {:else}
                    <ChevronRight size={14} class="text-on-surface-faint" />
                {/if}
                <Variable size={14} class="text-on-surface-muted" />
                <span class="text-on-surface text-sm font-semibold">Environment variables</span>
                {#if env.length > 0}
                    <span
                        class="bg-surface-sunken text-on-surface-muted rounded-full px-1.5 py-0.5 text-xs"
                    >
                        {env.length}
                    </span>
                {/if}
            </div>
        </button>
        {#if envExpanded}
            <div class="border-outline-faint border-t px-4 py-3">
                <KeyValueCollection
                    label="Environment variables"
                    bind:value={env}
                    keyPlaceholder="VARIABLE_NAME"
                    valuePlaceholder="value"
                    emptyText="No environment variables. Add variables your script needs at runtime."
                    hint="Available inside the container as standard environment variables."
                    {readonly}
                />
            </div>
        {/if}
    </div>

    <!-- Volumes section -->
    <div class="border-outline bg-surface-raised overflow-hidden rounded-md border shadow-sm">
        <button
            type="button"
            class="hover:bg-surface-sunken flex w-full items-center justify-between px-4 py-3 text-left transition-colors"
            onclick={() => (volumesExpanded = !volumesExpanded)}
        >
            <div class="flex items-center gap-2">
                {#if volumesExpanded}
                    <ChevronDown size={14} class="text-on-surface-faint" />
                {:else}
                    <ChevronRight size={14} class="text-on-surface-faint" />
                {/if}
                <HardDrive size={14} class="text-on-surface-muted" />
                <span class="text-on-surface text-sm font-semibold">Volumes</span>
                {#if volumes.length > 0}
                    <span
                        class="bg-surface-sunken text-on-surface-muted rounded-full px-1.5 py-0.5 text-xs"
                    >
                        {volumes.length}
                    </span>
                {/if}
            </div>
            <span class="text-on-surface-faint text-xs">optional</span>
        </button>
        {#if volumesExpanded}
            <div class="border-outline-faint border-t px-4 py-3">
                <ContainerVolumes bind:volumes {readonly} />
            </div>
        {/if}
    </div>

    <!-- Ports section -->
    <div class="border-outline bg-surface-raised overflow-hidden rounded-md border shadow-sm">
        <button
            type="button"
            class="hover:bg-surface-sunken flex w-full items-center justify-between px-4 py-3 text-left transition-colors"
            onclick={() => (portsExpanded = !portsExpanded)}
        >
            <div class="flex items-center gap-2">
                {#if portsExpanded}
                    <ChevronDown size={14} class="text-on-surface-faint" />
                {:else}
                    <ChevronRight size={14} class="text-on-surface-faint" />
                {/if}
                <Network size={14} class="text-on-surface-muted" />
                <span class="text-on-surface text-sm font-semibold">Ports</span>
                {#if ports.length > 0}
                    <span
                        class="bg-surface-sunken text-on-surface-muted rounded-full px-1.5 py-0.5 text-xs"
                    >
                        {ports.length}
                    </span>
                {/if}
            </div>
            <span class="text-on-surface-faint text-xs">optional</span>
        </button>
        {#if portsExpanded}
            <div class="border-outline-faint border-t px-4 py-3">
                <ContainerPorts bind:ports {readonly} />
            </div>
        {/if}
    </div>
</div>
