<!-- Shown on a runwisp.toml task its runner's TOML no longer declares. -->
<script lang="ts">
    import { Trash2 } from "@lucide/svelte";
    import { formatRelativeTime } from "@runwisp/ui";

    let { deletedAt }: { deletedAt: Date } = $props();
</script>

<div
    class="border-warning-400 bg-warning-soft text-warning-soft-text flex items-start gap-3 rounded-md border px-4 py-3"
>
    <Trash2 size={18} class="mt-0.5 shrink-0" />
    <div class="space-y-1 text-sm">
        <p class="font-semibold">
            Removed from the runner's runwisp.toml {formatRelativeTime(deletedAt)}.
        </p>
        <p>
            It is in the trash: it doesn't run and can't be edited, and it is deleted with its runs
            a week after removal. If the runwisp.toml declares it again, under this name or a new
            one with the same command, it comes back with its runs.
        </p>
    </div>
</div>
