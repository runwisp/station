<script lang="ts">
    import { page } from "$app/state";
    import { Button, ErrorState } from "@runwisp/ui";
    import { permissionLabel } from "#lib/auth/permissions.js";

    let perm = $derived(page.url.searchParams.get("perm") ?? "");
    let label = $derived(perm ? permissionLabel(perm) : "");
    // The station pages belong to whoever runs the station, not to an org.
    let operatorOnly = $derived(page.url.searchParams.get("reason") === "operator");

    function goBack() {
        if (window.history.length > 1) {
            window.history.back();
        } else {
            window.location.href = "/";
        }
    }
</script>

<div class="flex min-h-full items-center justify-center p-8">
    <h1 class="sr-only">You don't have access</h1>
    <ErrorState
        class="max-w-md"
        title="You don't have access"
        message={operatorOnly
            ? "Only the station operator can open this page."
            : label
              ? `This page requires the ${label} permission. Ask an organization owner to grant it.`
              : "You don't have permission to view this page. Ask an organization owner if you think this is a mistake."}
    >
        {#snippet actions()}
            <Button variant="secondary" onclick={goBack}>Go back</Button>
        {/snippet}
    </ErrorState>
</div>
