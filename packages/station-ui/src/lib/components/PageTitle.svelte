<script lang="ts">
    import { publishTrail, type TrailItem } from "../page-trail.svelte.js";

    // A section page's title. It reads as the last crumb of the top bar's
    // trail, as on the daemon. The heading stays for screen readers. A page's
    // buttons stay in the page, by the content they act on: the bar is too
    // busy for them to be found there.
    let {
        title,
        parents = [],
    }: {
        title: string;
        /** Crumbs before the title, e.g. Settings on a settings sub-page. */
        parents?: TrailItem[];
    } = $props();

    publishTrail(() => [...parents, { label: title }]);
</script>

<h1 class="sr-only">{title}</h1>
