<script lang="ts">
    import type { Snippet } from "svelte";
    import { publishActions, publishTrail, type TrailItem } from "../page-trail.svelte.js";

    // A section page's title. It reads as the last crumb of the top bar's
    // trail, as on the daemon, and the page's buttons sit in the bar beside
    // it, so the page body starts with its content. The heading stays for
    // screen readers.
    let {
        title,
        parents = [],
        actions,
    }: {
        title: string;
        /** Crumbs before the title, e.g. Settings on a settings sub-page. */
        parents?: TrailItem[];
        actions?: Snippet;
    } = $props();

    publishTrail(() => [...parents, { label: title }]);
    publishActions(() => actions);
</script>

<h1 class="sr-only">{title}</h1>
