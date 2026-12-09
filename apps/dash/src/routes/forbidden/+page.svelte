<script lang="ts">
    import { page } from "$app/state";
    import { Button } from "@runwisp/ui";
    import { ShieldOff } from "@lucide/svelte";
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
    <div
        class="flex max-w-md flex-col items-center gap-4 rounded-[3px] bg-surface-raised p-8 text-center shadow-card"
    >
        <div
            class="flex h-12 w-12 items-center justify-center rounded-full text-warning-soft-text bevel-warning-soft-text"
        >
            <ShieldOff size={24} />
        </div>
        <div class="space-y-1">
            <h1 class="text-xl font-semibold text-on-surface">You don't have access</h1>
            <p class="text-sm text-on-surface-muted">
                {#if operatorOnly}
                    Only the station operator can open this page.
                {:else if label}
                    This page requires the <strong>{label}</strong> permission. Ask an organization owner
                    to grant it.
                {:else}
                    You don't have permission to view this page. Ask an organization owner if you
                    think this is a mistake.
                {/if}
            </p>
        </div>
        <Button variant="secondary" onclick={goBack}>Go back</Button>
    </div>
</div>
