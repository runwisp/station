<script lang="ts">
    import type { Snippet } from "svelte";

    // RequireOrg gates page content on an authenticated user with an active
    // org, rendering the shared "Loading organization…" skeleton otherwise. This
    // is the per-page counterpart to the layout's `showShell` guard: it covers
    // the brief initial-load window where `data.user` is still null before the
    // layout's redirect effect runs, so leaf pages don't flash empty.
    //
    // Note: this does not narrow the caller's `user` for the children snippet.
    // Pages that read `user` inside the block use `user!` (guaranteed present
    // here), the same convention the layout uses for its shell.
    let {
        user,
        children,
        message = "Loading organization...",
    }: {
        user: { activeOrgId?: string | null } | null | undefined;
        children: Snippet;
        message?: string;
    } = $props();
</script>

{#if user && user.activeOrgId}
    {@render children()}
{:else}
    <div class="p-8 text-center text-on-surface-muted">{message}</div>
{/if}
