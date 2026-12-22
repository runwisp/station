<!-- A page whose data didn't load: the error alone, with Retry and, on a detail page, the way back. -->
<script lang="ts">
    import { ErrorState, LinkButton } from "@runwisp/ui";

    let {
        title,
        message,
        onRetry,
        back,
    }: {
        title: string;
        message: string;
        onRetry: () => void;
        back?: { href: string; label: string };
    } = $props();
</script>

<div class="p-8">
    <ErrorState {title} {message} {onRetry} actions={back && backLink} />
</div>

{#snippet backLink()}
    <LinkButton variant="ghost" href={back?.href}>{back?.label}</LinkButton>
{/snippet}
