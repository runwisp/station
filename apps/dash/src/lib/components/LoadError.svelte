<!-- A page whose data didn't load: the error alone, with Retry and, on a detail page, the way back. -->
<script lang="ts">
    import { page } from "$app/state";
    import { ErrorState, LinkButton } from "@runwisp/ui";
    import { PageTitle } from "@runwisp/station-ui";
    import { makeNavigation, sectionTitle } from "#lib/navigation.js";
    import { pageTitle } from "#lib/page-title.svelte.js";

    let {
        title,
        message,
        notFoundTitle,
        onRetry,
        back,
    }: {
        title: string;
        message: string;
        /** The title when what the page is about doesn't exist; a retry won't bring it back. */
        notFoundTitle?: string;
        onRetry: () => void;
        back?: { href: string; label: string };
    } = $props();

    const heading = $derived(notFoundTitle || title);

    // The page that failed never got to publish its own title and trail.
    const user = $derived(page.data.user);
    const navigation = $derived(
        makeNavigation(page.url, user?.permissions ?? [], !!user?.instance.operator),
    );
    const section = $derived(navigation.flatMap((g) => g.items).find((i) => i.active));

    $effect(() => {
        if (!back) return;
        pageTitle.failed = heading;
        return () => (pageTitle.failed = "");
    });
</script>

<PageTitle
    title={back ? heading : sectionTitle(page.url.pathname, navigation) || heading}
    parents={section && section.href !== page.url.pathname
        ? [{ label: section.label, href: section.href }]
        : []}
/>

<div class="p-8">
    <ErrorState
        title={heading}
        {message}
        onRetry={notFoundTitle ? undefined : onRetry}
        actions={back && backLink}
    />
</div>

{#snippet backLink()}
    <LinkButton variant="ghost" href={back?.href}>{back?.label}</LinkButton>
{/snippet}
