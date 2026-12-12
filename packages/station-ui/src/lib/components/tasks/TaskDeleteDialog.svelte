<script lang="ts">
    import { AlertDialog } from "@runwisp/ui";
    import { taskRef } from "@runwisp/station-common";
    import type { TaskRow } from "./types.js";
    import { deletableCopies } from "./task-rows.js";

    interface Props {
        open?: boolean;
        /** The list rows to delete; only their deletable copies go. */
        rows: TaskRow[];
        onConfirm: () => void;
    }

    let { open = $bindable(false), rows, onConfirm }: Props = $props();

    // "Delete nightly/backup?" for one task, "Delete backup on 3 runners?"
    // for one on several, "Delete 3 tasks?" for several.
    const copies = $derived(deletableCopies(rows));
    const name = $derived.by(() => {
        if (rows.length !== 1) return "";
        const t = rows[0];
        return copies.length > 1
            ? `${t.name} on ${copies.length} runners`
            : taskRef(copies[0]?.runnerId ?? t.runnerId, t.name);
    });
</script>

<AlertDialog
    bind:open
    title={name ? `Delete ${name}?` : `Delete ${rows.length} tasks?`}
    confirmLabel="Delete"
    {onConfirm}
>
    <div class="text-on-surface-muted">
        {#if name}
            Delete <strong class="break-all">{name}</strong>, with its schedules and runs? This
            can't be undone.
        {:else}
            Delete <strong>{rows.length} tasks</strong>, with their schedules and runs? This can't
            be undone.
        {/if}
    </div>
</AlertDialog>
