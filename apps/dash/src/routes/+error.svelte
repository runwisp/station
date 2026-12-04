<script lang="ts">
    import { goto } from "$app/navigation";
    import { page } from "$app/state";
    import { Button } from "@runwisp/ui";
    import { CircleAlert, MapPinOff } from "@lucide/svelte";

    let notFound = $derived(page.status === 404);
</script>

<svelte:head>
    <title>{notFound ? "Page not found" : "Error"} · RunWisp Station</title>
</svelte:head>

<div class="flex min-h-full items-center justify-center p-8">
    <div
        class="flex max-w-md flex-col items-center gap-4 rounded-[3px] border border-outline bg-surface-raised p-8 text-center shadow-sm"
    >
        <div
            class="flex h-12 w-12 items-center justify-center rounded-full text-warning-soft-text bevel-warning-soft-text"
        >
            {#if notFound}<MapPinOff size={24} />{:else}<CircleAlert size={24} />{/if}
        </div>
        <div class="space-y-1">
            <h1 class="text-xl font-semibold text-on-surface">
                {notFound ? "Page not found" : "Something went wrong"}
            </h1>
            <p class="text-sm text-on-surface-muted">
                {#if notFound}
                    There's nothing at <code>{page.url.pathname}</code>. It may have been deleted,
                    or the link is wrong.
                {:else}
                    {page.error?.message ?? "An unexpected error occurred."} Try reloading the page.
                {/if}
            </p>
        </div>
        <Button variant="secondary" onclick={() => goto("/")}>Back to the dashboard</Button>
    </div>
</div>
