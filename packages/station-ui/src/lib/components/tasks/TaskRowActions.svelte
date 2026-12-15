<script lang="ts">
    import { Dropdown } from "@runwisp/ui";
    import { taskRef } from "@runwisp/station-common";
    import { SquarePen, Trash, Play, Copy } from "@lucide/svelte";
    import { MANUAL_TRIGGER_OFF } from "./status-display.js";
    import type { TaskRow } from "./types.js";
    import { copiesOf } from "./task-rows.js";

    // A task list row's actions menu.
    let {
        row,
        starting,
        deletable,
        onRunNow,
        onEdit,
        onDuplicate,
        onDelete,
        canEdit = false,
    }: {
        row: TaskRow;
        /** Some row's Run now is still opening its run. */
        starting: boolean;
        deletable: boolean;
        onRunNow?: () => void;
        onEdit: () => void;
        onDuplicate?: () => void;
        /** Omit to hide Delete (read-only members). */
        onDelete?: () => void;
        /** Labels the open action "Edit configuration" over "View configuration". */
        canEdit?: boolean;
    } = $props();
    const runners = $derived(copiesOf(row).length);
</script>

<Dropdown
    items={[
        // A service is always-on and driven from its page header (start/stop/
        // restart), never dispatched as a one-off run, so omit "Run now" for it.
        ...(row.kind === "service" || !onRunNow
            ? []
            : [
                  {
                      label: runners > 1 ? `Run on ${runners} runners` : "Run now",
                      icon: Play,
                      disabled: row.deletedAt != null || starting || row.manualTrigger === false,
                      // TODO(disabledReason): move to the Dropdown item's disabledReason.
                      title: row.manualTrigger === false ? MANUAL_TRIGGER_OFF : undefined,
                      onClick: onRunNow,
                  },
              ]),
        {
            label: canEdit ? "Edit configuration" : "View configuration",
            icon: SquarePen,
            onClick: onEdit,
        },
        ...(onDuplicate ? [{ label: "Duplicate", icon: Copy, onClick: onDuplicate }] : []),
        ...(onDelete
            ? [
                  { divider: true },
                  {
                      label: row.deletedAt ? "Delete permanently" : "Delete",
                      icon: Trash,
                      danger: true,
                      disabled: !deletable,
                      // TODO(disabledReason): move to the Dropdown item's disabledReason.
                      title: deletable
                          ? undefined
                          : "Defined in the runner's runwisp.toml. Disable it instead, or remove it from the TOML.",
                      onClick: onDelete,
                  },
              ]
            : []),
    ]}
    triggerLabel="Actions for {runners > 1
        ? row.displayName
        : taskRef(row.runnerId, row.displayName)}"
/>
