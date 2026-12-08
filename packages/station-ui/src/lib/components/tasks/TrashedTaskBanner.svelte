<!-- Shown on a runwisp.toml task its runner's TOML no longer declares. -->
<script lang="ts">
    import { Trash2 } from "@lucide/svelte";
    import { formatRelativeTime } from "@runwisp/ui";

    let { deletedAt }: { deletedAt: Date } = $props();
</script>

<div
    class="text-warning-soft-text bevel-warning-soft-text flex items-center gap-3 rounded-[3px] px-4 py-2.5 text-sm"
>
    <Trash2 size={16} class="shrink-0" />
    <p>
        <span class="text-on-surface font-semibold"
            >Removed from the runner's runwisp.toml {formatRelativeTime(deletedAt)}.</span
        >
        <span
            class="text-on-surface-muted"
            title="If the runwisp.toml declares it again, under this name or a new one with the same command, it comes back with its runs."
            >It won't run or take edits, and it's deleted with its runs a week after removal unless
            the file declares it again.</span
        >
    </p>
</div>
