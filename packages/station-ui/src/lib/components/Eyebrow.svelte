<!-- The small uppercase mono label over a value or a group ("Hostname",
     "Permissions"). One home for the style. -->
<script lang="ts">
    import type { Snippet } from "svelte";

    let {
        as = "div",
        for: htmlFor,
        children,
        class: className = "",
    }: {
        as?: "div" | "span" | "dt" | "label" | "h4";
        for?: string;
        children: Snippet;
        class?: string;
    } = $props();
</script>

<svelte:element
    this={as}
    for={as === "label" ? htmlFor : undefined}
    class="text-on-surface-faint font-mono text-[11px] font-medium tracking-[0.14em] uppercase {className}"
>
    {@render children()}
</svelte:element>
