<script lang="ts">
    import type { Snippet } from "svelte";

    // RequireOrg gates page content on an authenticated user with an active
    // org, rendering nothing otherwise (no text flash). This
    // is the per-page counterpart to the layout's `showShell` guard: it covers
    // the brief initial-load window where `data.user` is still null before the
    // layout's redirect effect runs.
    //
    // Note: this does not narrow the caller's `user` for the children snippet.
    // Pages that read `user` inside the block use `user!` (guaranteed present
    // here), the same convention the layout uses for its shell.
    let {
        user,
        children,
    }: {
        user: { activeOrgId?: string | null } | null | undefined;
        children: Snippet;
    } = $props();
</script>

{#if user && user.activeOrgId}
    {@render children()}
{/if}
