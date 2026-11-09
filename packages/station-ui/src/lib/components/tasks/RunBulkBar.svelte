<script lang="ts">
    import { CircleStop, RotateCcw, Trash, Undo2, X } from "@lucide/svelte";
    import { AlertDialog, Button } from "@runwisp/ui";
    import type { RunBulkOp, TaskRun } from "./types.js";

    // The bar over a run table with rows selected: Restore in the trash view,
    // Rerun/Stop/Delete otherwise.
    let {
        selectedRows = $bindable(),
        onBulk,
        bulkOps,
        trashView,
        service,
    }: {
        selectedRows: TaskRun[];
        /** Performs the op and refetches; resolves so the selection can clear. */
        onBulk: (op: RunBulkOp, ids: string[]) => Promise<void>;
        bulkOps: RunBulkOp[];
        trashView: boolean;
        /** A service's runs: no Rerun, and Stop is pointless (the instance comes back). */
        service: boolean;
    } = $props();

    const allowed = (op: RunBulkOp) => bulkOps.includes(op);

    let bulkBusy = $state(false);

    // Stopping running runs can't be undone and a multi-row re-run
    // launches that many runs, so both ask first. Delete goes to the trash
    // (restorable) and runs straight away.
    let confirmOp = $state<"cancel" | "rerun">("cancel");
    let confirmOpen = $state(false);

    function requestBulk(op: RunBulkOp) {
        if (op === "cancel" || (op === "rerun" && selectedRows.length > 1)) {
            confirmOp = op;
            confirmOpen = true;
            return;
        }
        void runBulk(op);
    }

    async function runBulk(op: RunBulkOp) {
        if (bulkBusy || selectedRows.length === 0) return;
        bulkBusy = true;
        try {
            await onBulk(
                op,
                selectedRows.map((r) => r.id),
            );
            // Parent has refetched the relevant list; drop the now-stale selection.
            selectedRows = [];
        } finally {
            bulkBusy = false;
        }
    }
</script>

<AlertDialog
    bind:open={confirmOpen}
    title={confirmOp === "cancel"
        ? `Stop ${selectedRows.length} run${selectedRows.length === 1 ? "" : "s"}?`
        : `Rerun ${selectedRows.length} runs?`}
    description={confirmOp === "cancel"
        ? "Running runs are stopped on their runners. Finished ones are skipped."
        : "Each selected run starts again as a new run."}
    confirmLabel={confirmOp === "cancel" ? "Stop" : "Rerun"}
    confirmVariant={confirmOp === "cancel" ? "danger" : "primary"}
    onConfirm={() => runBulk(confirmOp)}
/>

{#if selectedRows.length > 0}
    <div
        class="border-outline bg-surface/30 flex items-center justify-end gap-3 border-b px-4 py-2"
    >
        <div class="flex items-center gap-2">
            <span class="text-on-surface-muted text-xs">{selectedRows.length} selected</span>
            {#if trashView}
                {#if allowed("restore")}
                    <Button
                        size="sm"
                        variant="secondary"
                        loading={bulkBusy}
                        onclick={() => runBulk("restore")}
                    >
                        <Undo2 size={14} />
                        Restore
                    </Button>
                {/if}
            {:else}
                {#if !service && allowed("rerun")}
                    <Button
                        size="sm"
                        variant="secondary"
                        loading={bulkBusy}
                        onclick={() => requestBulk("rerun")}
                    >
                        <RotateCcw size={14} />
                        Rerun
                    </Button>
                {/if}
                {#if !service && allowed("cancel")}
                    <Button
                        size="sm"
                        variant="secondary"
                        loading={bulkBusy}
                        onclick={() => requestBulk("cancel")}
                    >
                        <CircleStop size={14} />
                        Stop
                    </Button>
                {/if}
                {#if allowed("delete")}
                    <Button
                        size="sm"
                        variant="danger"
                        loading={bulkBusy}
                        onclick={() => runBulk("delete")}
                    >
                        <Trash size={14} />
                        Delete
                    </Button>
                {/if}
            {/if}
            <button
                class="text-on-surface-faint hover:bg-surface-sunken hover:text-on-surface rounded-md p-1 transition-colors"
                title="Clear selection"
                onclick={() => (selectedRows = [])}
            >
                <X size={14} />
            </button>
        </div>
    </div>
{/if}
