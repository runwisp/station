<script lang="ts">
    import { AccordionItem, Badge } from "@runwisp/ui";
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

<div class="divide-outline-faint divide-y">
    <AccordionItem bind:open={envExpanded}>
        {#snippet title()}{@render heading("Environment variables", env.length)}{/snippet}
        <KeyValueCollection
            label="Environment variables"
            bind:value={env}
            keyPlaceholder="VARIABLE_NAME"
            valuePlaceholder="value"
            emptyText="No environment variables"
            {readonly}
        />
    </AccordionItem>
    <AccordionItem bind:open={volumesExpanded}>
        {#snippet title()}{@render heading("Volumes", volumes.length)}{/snippet}
        <ContainerVolumes bind:volumes {readonly} />
    </AccordionItem>
    <AccordionItem bind:open={portsExpanded}>
        {#snippet title()}{@render heading("Ports", ports.length)}{/snippet}
        <ContainerPorts bind:ports {readonly} />
    </AccordionItem>
</div>

{#snippet heading(label: string, count: number)}
    <span class="flex items-center gap-2">
        {label}
        {#if count > 0}<Badge size="sm">{count}</Badge>{/if}
    </span>
{/snippet}
