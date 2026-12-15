<script lang="ts">
    import { goto } from "$app/navigation";
    import { page } from "$app/state";
    import { Button, ErrorState } from "@runwisp/ui";

    let notFound = $derived(page.status === 404);
    let title = $derived(notFound ? "Page not found" : "Something went wrong");
</script>

<svelte:head>
    <title>{notFound ? "Page not found" : "Error"} · RunWisp Station</title>
</svelte:head>

<div class="flex min-h-full items-center justify-center p-8">
    <h1 class="sr-only">{title}</h1>
    <ErrorState
        class="max-w-md"
        {title}
        message={notFound
            ? `There's nothing at ${page.url.pathname}. It may have been deleted, or the link is wrong.`
            : `${page.error?.message ?? "An unexpected error occurred."} Try reloading the page.`}
    >
        {#snippet actions()}
            <Button variant="secondary" onclick={() => goto("/")}>Back to the dashboard</Button>
        {/snippet}
    </ErrorState>
</div>
