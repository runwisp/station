<script lang="ts">
    // Size the lockup with a font-size class; the "Station" line scales with it.
    let { class: className = "" }: { class?: string } = $props();
</script>

<span class="flex flex-col font-sans leading-none {className}">
    <span class="text-on-surface font-bold tracking-[-0.02em]">RunWisp</span>
    <span
        class="text-on-surface-faint mt-[0.3em] text-[0.5em] font-semibold tracking-[0.4em] uppercase"
        >Station</span
    >
</span>
