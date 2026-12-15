<script lang="ts">
    import { AccordionItem, CodeBlock } from "@runwisp/ui";

    let { dockerfile }: { dockerfile: string } = $props();
</script>

{#if dockerfile}
    <AccordionItem variant="framed">
        {#snippet title()}
            Generated Dockerfile
        {/snippet}
        <CodeBlock code={dockerfile} size="sm" />
    </AccordionItem>
{/if}
