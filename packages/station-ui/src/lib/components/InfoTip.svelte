<!-- An info circle that explains on hover, focus or tap, so explanations
     don't crowd the page. Touch screens have no hover, so a tap opens it
     and tapping elsewhere closes it. -->
<script lang="ts">
    import { Info } from "@lucide/svelte";
    import { floating } from "@runwisp/ui/actions/floating.js";
    import { portal } from "@runwisp/ui/actions/portal.js";

    let { text, class: className = "" }: { text: string; class?: string } = $props();

    let open = $state(false);
    let hover = $state(false);
    let button = $state<HTMLElement | null>(null);
</script>

<button
    bind:this={button}
    type="button"
    aria-label={text}
    class="text-on-surface-faint hover:text-on-surface-muted inline-flex cursor-help align-middle {className}"
    onmouseenter={() => (hover = true)}
    onmouseleave={() => (hover = false)}
    onfocus={() => (open = true)}
    onclick={() => (open = true)}
    onblur={() => (open = false)}
    onkeydown={(e) => e.key === "Escape" && (open = false)}
>
    <Info size={14} strokeWidth={2} />
</button>

<!-- Portalled to <body>: inside a frosted card (the run header) its backdrop
     blur would only see that card, leaving the text over unblurred log. -->
{#if open || hover}
    <span
        use:portal
        use:floating={{ reference: button, placement: "right-start", offset: 8, padding: 8 }}
        aria-hidden="true"
        class="frost frost-raised shadow-float text-on-surface pointer-events-none absolute top-0 left-0 z-50 w-max max-w-xs rounded-[3px] border px-2.5 py-1.5 font-sans text-xs leading-snug"
        >{text}</span
    >
{/if}
