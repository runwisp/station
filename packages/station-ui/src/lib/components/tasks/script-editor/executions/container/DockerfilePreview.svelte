<script lang="ts">
    import { FileCode } from "@lucide/svelte";
    import { AccordionItem, CodeBlock } from "@runwisp/ui";

    let { dockerfile }: { dockerfile: string } = $props();
</script>

{#if dockerfile}
    <AccordionItem variant="framed" class="shadow-sm">
        {#snippet title()}
            <span class="flex items-center justify-between gap-2">
                <span class="flex items-center gap-2">
                    <FileCode size={14} class="text-on-surface-muted" />
                    Generated Dockerfile
                </span>
                <span class="text-on-surface-faint text-xs">preview</span>
            </span>
        {/snippet}
        <CodeBlock code={dockerfile} size="sm" />
    </AccordionItem>
{/if}
