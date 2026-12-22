<!-- Over the list: machines that stopped pinging, one line each instead of a
     red row per check-in, and who still uses a rotated-out key. -->
<script lang="ts">
    import { Button } from "@runwisp/ui";
    import { formatCalendarDate, formatRelativeTime } from "@runwisp/ui/utils/format.js";
    import { plural } from "@runwisp/station-common";
    import type { CheckInList } from "./checkins.js";

    let {
        list,
        machine,
        oldKeyOnly,
        canEdit,
        now,
        onMachine,
        onOldKey,
        onRemove,
    }: {
        list: CheckInList;
        /** The machine the list is filtered to. */
        machine: string;
        oldKeyOnly: boolean;
        canEdit: boolean;
        now: Date;
        onMachine: (machine: string) => void;
        onOldKey: () => void;
        onRemove: (machine: string) => Promise<void>;
    } = $props();

    const SHOWN = 3;
    let all = $state(false);
    const down = $derived(list.downMachines.filter((d) => !machine || d.machine === machine));
    const shown = $derived(all ? down : down.slice(0, SHOWN));
    // The station names the latest 20.
    const hidden = $derived((machine ? down.length : list.downMachineCount) - shown.length);
    let removing = $state("");
</script>

{#if list.oldKey && !oldKeyOnly}
    <div
        class="flex flex-wrap items-center gap-x-4 gap-y-2 rounded-[3px] py-2 pr-2 pl-4 text-sm text-warning-soft-text bevel-warning-soft-text"
        role="status"
    >
        <span class="min-w-0 flex-1">
            <span class="font-medium"
                >{plural(list.oldKey.machines, "machine")} still {list.oldKey.machines === 1
                    ? "pings"
                    : "ping"} with the old key</span
            >
            · it stops working on {formatCalendarDate(list.oldKey.until)}
        </span>
        <Button size="sm" variant="secondary" onclick={onOldKey}>Show them</Button>
    </div>
{/if}

{#each shown as d (d.machine)}
    <div
        class="flex flex-wrap items-center gap-x-4 gap-y-2 rounded-[3px] py-2 pr-2 pl-4 text-sm text-danger-soft-text bevel-danger-soft-text"
        role="status"
    >
        <span class="min-w-[min(100%,16rem)] flex-1">
            <span class="font-medium"
                ><span class="font-mono">{d.machine}</span> stopped pinging</span
            >
            · last ping {formatRelativeTime(d.lastPingAt, now)} · {d.missed} of
            {plural(d.checkIns, "check-in")} missed so far
        </span>
        <span class="flex flex-wrap gap-2">
            {#if !machine}
                <Button size="sm" variant="secondary" onclick={() => onMachine(d.machine)}
                    >Show its check-ins</Button
                >
            {/if}
            {#if canEdit}
                <!-- No confirm: its next ping brings it back. -->
                <Button
                    size="sm"
                    variant="secondary"
                    loading={removing === d.machine}
                    onclick={async () => {
                        removing = d.machine;
                        await onRemove(d.machine);
                        removing = "";
                    }}>Remove {d.machine}</Button
                >
            {/if}
        </span>
    </div>
{/each}
{#if hidden > 0}
    {#if !all}
        <Button size="sm" variant="ghost" onclick={() => (all = true)}
            >{plural(hidden, "more machine")} stopped pinging</Button
        >
    {:else}
        <p class="text-sm text-on-surface-muted">
            {plural(hidden, "more machine")} stopped pinging
        </p>
    {/if}
{/if}
