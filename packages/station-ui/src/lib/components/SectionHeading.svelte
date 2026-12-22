<!-- The uppercase mono heading over a section of a form or detail page
     ("Type", "Concurrency and limits"). One home for the style, no icon. -->
<script lang="ts">
    import type { Snippet } from "svelte";

    let { children }: { children: Snippet } = $props();
</script>

<h3
    data-rw-heading
    class="text-on-surface-muted font-mono text-xs font-medium tracking-[0.14em] uppercase"
>
    {@render children()}
</h3>
