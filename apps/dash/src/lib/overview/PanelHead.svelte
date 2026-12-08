<script lang="ts">
    import { ArrowRight } from "@lucide/svelte";
    import { Heading } from "@runwisp/ui";

    // An overview card's title row: the title, a muted mono readout, and a
    // link to the full list. Cards start it 24px from their top edge so
    // titles in a row share a baseline.
    let { title, meta, href }: { title: string; meta?: string; href: string } = $props();
</script>

<div class="flex items-center gap-3">
    <Heading level={2} size="sm" class="flex-1">{title}</Heading>
    {#if meta}
        <span class="font-mono text-xs text-on-surface-faint tabular-nums">{meta}</span>
    {/if}
    <a
        {href}
        class="-mr-1.5 flex items-center gap-1 rounded-[3px] px-1.5 py-0.5 font-mono text-xs text-on-surface-muted hover:text-on-surface hover:bevel-neutral"
    >
        View all <ArrowRight size={12} />
    </a>
</div>
