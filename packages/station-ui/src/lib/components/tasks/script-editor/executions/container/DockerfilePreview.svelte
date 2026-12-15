<script lang="ts">
    import { FileCode } from "@lucide/svelte";
    import { AccordionItem, CodeBlock } from "@runwisp/ui";

    let { dockerfile }: { dockerfile: string } = $props();
</script>

{#if dockerfile}
    <AccordionItem variant="framed">
        {#snippet title()}
            <span class="flex items-center gap-2">
                <FileCode size={14} class="text-on-surface-muted" />
                Generated Dockerfile
            </span>
        {/snippet}
        <CodeBlock code={dockerfile} size="sm" />
    </AccordionItem>
{/if}
