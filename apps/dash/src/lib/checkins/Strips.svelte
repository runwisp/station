<!-- The last expected pings at a glance, oldest left: a strip per machine, or
     with many machines how many missed or failed each one. -->
<script lang="ts">
    import { Card } from "@runwisp/ui";
    import { formatRelativeTime } from "@runwisp/ui/utils/format.js";
    import { dayTime, STATES, type CheckInDetail } from "./checkins.js";

    let {
        checkIn,
        machine,
        slot,
        now,
        onMachine,
        onSlot,
    }: {
        checkIn: CheckInDetail;
        /** The machine the page is filtered to. */
        machine: string;
        /** The expected ping, by its place in slots, the pings are filtered to; -1 for none. */
        slot: number;
        now: Date;
        onMachine: (machine: string) => void;
        onSlot: (slot: number) => void;
    } = $props();

    type Cell = CheckInDetail["strips"][number]["cells"][number];
    // Shape as well as colour: a failure stands lower, a missed ping is hollow.
    const CELLS: Record<Cell, { word: string; look: string }> = {
        ok: { word: "On time", look: "h-full bg-success-surface/70" },
        late: { word: "Late", look: "h-3/4 bg-warning-surface" },
        failed: { word: "Failed", look: "h-1/2 bg-danger-surface" },
        missed: { word: "Missed", look: "h-full border border-danger-surface" },
        none: { word: "", look: "h-1/4 bg-outline" },
    };

    const byName = $derived(new Map(checkIn.machineList.map((m) => [m.machine, m])));
    // The station's order, worst first, with web-2 before web-10 in each state.
    const strips = $derived.by(() => {
        const rank = Object.keys(STATES);
        const of = (s: { machine: string }) => rank.indexOf(byName.get(s.machine)?.state ?? "ok");
        return [...checkIn.strips].sort(
            (a, b) =>
                of(a) - of(b) || a.machine.localeCompare(b.machine, undefined, { numeric: true }),
        );
    });
    const used = $derived(
        (["ok", "late", "failed", "missed"] as const).filter((k) =>
            checkIn.strips.some((s) => s.cells.includes(k)),
        ),
    );
    const named = $derived(checkIn.machineList.length > 1 && !machine);
    const time = (i: number) => dayTime(checkIn.slots[i], now);

    const most = $derived(Math.max(1, ...checkIn.bad));
    function summary(cells: Cell[]): string {
        const n = (c: Cell) => cells.filter((x) => x === c).length;
        const bad = [n("missed") && `${n("missed")} missed`, n("failed") && `${n("failed")} failed`]
            .filter(Boolean)
            .join(", ");
        return `${bad || "None missed or failed"} of the last ${cells.length - n("none")}`;
    }
</script>

{#snippet axis()}
    <div class="flex justify-between gap-3 font-mono text-xs text-on-surface-faint">
        <span>{time(0)}</span>
        <span>{time(checkIn.slots.length - 1)}</span>
    </div>
{/snippet}

{#if checkIn.bad.length > 0}
    <Card padding="md">
        <h2 class="mb-3 font-mono text-xs font-medium text-on-surface-muted">
            Machines that missed or failed
        </h2>
        <div class="flex h-24 items-end gap-[3px]">
            {#each checkIn.bad as n, i (i)}
                {#if n > 0}
                    <button
                        type="button"
                        class="flex min-w-0 flex-1 flex-col items-center gap-1 rounded-[2px] text-on-surface-muted hover:text-on-surface {slot ===
                        i
                            ? 'text-on-surface bevel-primary'
                            : ''}"
                        aria-pressed={slot === i}
                        aria-label="{time(i)}: {n} of {checkIn.machineList.length}"
                        title="{time(i)}: {n} of {checkIn.machineList.length}"
                        onclick={() => onSlot(slot === i ? -1 : i)}
                    >
                        <span class="font-mono text-[10px] leading-3 tabular-nums">{n}</span>
                        <span
                            class="w-full rounded-[2px] bg-danger-surface"
                            style="height: {Math.max(4, Math.round((72 * n) / most))}px"
                        ></span>
                    </button>
                {:else}
                    <span class="h-1 min-w-0 flex-1 rounded-[2px] bg-outline" title="{time(i)}: 0"
                    ></span>
                {/if}
            {/each}
        </div>
        <div class="mt-2">{@render axis()}</div>
    </Card>
{:else if checkIn.strips.length > 0}
    <Card padding="md">
        <div class="space-y-2">
            {#each strips as s (s.machine)}
                {@const m = byName.get(s.machine)}
                <div class="flex flex-wrap items-center gap-x-3 gap-y-1">
                    {#if named}
                        <button
                            type="button"
                            class="w-28 shrink-0 truncate text-left font-mono text-xs text-on-surface hover:text-primary"
                            title={s.machine}
                            disabled={!s.machine}
                            onclick={() => onMachine(s.machine)}>{s.machine || "Not named"}</button
                        >
                    {/if}
                    {#if m?.state === "connected"}
                        <span class="flex-1 text-xs text-on-surface-muted">Not on schedule yet</span
                        >
                    {:else}
                        <div
                            class="flex h-5 min-w-0 flex-1 items-end gap-[3px] max-sm:order-last max-sm:basis-full"
                            role="img"
                            aria-label={summary(s.cells)}
                        >
                            {#each s.cells as cell, i (i)}
                                <span
                                    class="min-w-0 flex-1 rounded-[2px] {CELLS[cell].look}"
                                    title={time(i) +
                                        (CELLS[cell].word && `: ${CELLS[cell].word.toLowerCase()}`)}
                                ></span>
                            {/each}
                        </div>
                    {/if}
                    {#if named && m}
                        <span
                            class="shrink-0 text-right font-mono text-xs text-on-surface-muted max-sm:ml-auto sm:w-28"
                            >{formatRelativeTime(m.lastPingAt, now)}</span
                        >
                    {/if}
                </div>
            {/each}
        </div>
        <div class="mt-2 {named ? 'sm:mr-31 sm:ml-31' : ''}">{@render axis()}</div>
        {#if used.length > 1}
            <ul class="mt-3 flex flex-wrap gap-x-4 gap-y-1 text-xs text-on-surface-muted">
                {#each used as k (k)}
                    <li class="flex items-center gap-1.5">
                        <span class="flex h-3 w-2 items-end" aria-hidden="true"
                            ><span class="w-full rounded-[1px] {CELLS[k].look}"></span></span
                        >
                        {CELLS[k].word}
                    </li>
                {/each}
            </ul>
        {/if}
    </Card>
{/if}
