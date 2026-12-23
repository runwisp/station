<script lang="ts">
    import { encode } from "uqr";

    let { text }: { text: string } = $props();

    // Four modules of white around it, which scanners rely on.
    const qr = $derived(encode(text, { border: 4 }));
    const path = $derived(
        qr.data
            .flatMap((row, y) => row.map((dark, x) => (dark ? `M${x} ${y}h1v1h-1z` : "")))
            .join(""),
    );
</script>

<!-- Black on white in both themes: some scanners can't read an inverted code. -->
<svg
    viewBox="0 0 {qr.size} {qr.size}"
    shape-rendering="crispEdges"
    class="size-52 rounded-[3px] bg-white"
    aria-hidden="true"
>
    <path d={path} fill="black" />
</svg>
