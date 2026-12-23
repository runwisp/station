<!-- A check-in's Pings tab: what needs attention, the last expected pings at a
     glance, then every ping, newest first. -->
<script lang="ts">
    import { untrack } from "svelte";
    import { DataGrid, Input } from "@runwisp/ui";
    import { formatFullDateTime } from "@runwisp/ui/utils/format.js";
    import { X } from "@lucide/svelte";
    import { CursorPager, CursorPages, pagerVisible } from "@runwisp/station-ui";
    import { apiClient } from "#lib/api/client.js";
    import { toastError, unwrap } from "#lib/api/errors.js";
    import CheckInHero from "./CheckInHero.svelte";
    import StateLabel from "./StateLabel.svelte";
    import Strips from "./Strips.svelte";
    import { dayTime, lasted, type CheckInDetail, type Ping } from "./checkins.js";

    let {
        checkIn,
        machine,
        orgId,
        canEdit,
        now,
        onMachine,
        onChanged,
        onSetSchedule,
    }: {
        checkIn: CheckInDetail;
        /** The machine the page is filtered to. */
        machine: string;
        orgId: string;
        canEdit: boolean;
        now: Date;
        onMachine: (machine: string) => void;
        onChanged: () => Promise<void>;
        onSetSchedule: () => void;
    } = $props();

    const several = $derived(checkIn.machineList.length > 1);
    const onSchedule = $derived(checkIn.state !== "no_schedule" && checkIn.state !== "connected");

    // The expected ping picked in the chart, by its time: the chart moves on.
    let slotAt = $state("");
    const slot = $derived(checkIn.slots.indexOf(slotAt));
    // A ping may come a little early (checkin.Window).
    const EARLY = 5 * 60_000;
    const slotStart = (i: number) => {
        const at = checkIn.slots[i];
        return at ? new Date(Date.parse(at) - EARLY).toISOString() : undefined;
    };

    const pages = new CursorPages();
    let pings = $state<(Ping & { id: string })[]>([]);
    let loading = $state(true);
    $effect(() => {
        void checkIn; // it was just refreshed: refresh its pings
        const name = untrack(() => checkIn.name);
        const query = {
            after: pages.after,
            limit: pages.pageSize,
            machine: machine || undefined,
            // The chart counts failed and missed pings, so a column lists those.
            bad: !!slotAt || undefined,
            from: untrack(() => (slotAt ? slotStart(slot) : undefined)),
            to: untrack(() => (slotAt ? slotStart(slot + 1) : undefined)),
        };
        let stale = false;
        apiClient
            .GET("/api/v1/orgs/{orgId}/check-ins/{name}/pings", {
                params: { path: { orgId, name }, query },
            })
            .then(unwrap)
            .then(
                (res) => {
                    if (stale) return;
                    pings = res.pings.map((p) => ({ ...p, id: `${p.machine} ${p.at}` }));
                    pages.settle(res, res.pings.length);
                },
                (err) => !stale && loading && toastError(err, "Couldn't load the pings."),
            )
            .finally(() => !stale && (loading = false));
        return () => (stale = true);
    });

    function pick(m: string) {
        loading = true;
        pages.reset();
        onMachine(m);
    }
    function pickSlot(i: number) {
        loading = true;
        pages.reset();
        slotAt = i < 0 ? "" : checkIn.slots[i];
    }
</script>

{#snippet timeCell(p: Ping)}
    {@const text = dayTime(p.at, now)}
    <span class="text-sm whitespace-nowrap text-on-surface" title={formatFullDateTime(p.at)}
        >{text.charAt(0).toUpperCase() + text.slice(1)}</span
    >
{/snippet}
{#snippet machineCell(p: Ping)}
    <span class="font-mono text-sm text-on-surface-muted">{p.machine}</span>
{/snippet}
{#snippet resultCell(p: Ping)}
    <span class="flex flex-wrap items-center gap-x-2 text-sm">
        {#if p.exitCode === undefined}
            <StateLabel state="missed" />
        {:else if p.exitCode === 0}
            <StateLabel state="ok" label="Success" />
        {:else}
            <StateLabel state="failed" label="Exit code {p.exitCode}" />
        {/if}
        {#if p.lateSeconds > 0}
            <span class="text-on-surface-muted">· {lasted(p.lateSeconds)} late</span>
        {:else if p.offSchedule && checkIn.cron}
            <span class="text-on-surface-muted">· off schedule</span>
        {/if}
    </span>
{/snippet}
{#snippet chip(label: string, clear: () => void)}
    <button
        type="button"
        class="inline-flex items-center gap-1.5 rounded-[3px] px-3 py-2 font-mono text-sm text-primary bevel-primary"
        aria-label="Clear filter {label}"
        onclick={clear}
    >
        {label}
        <X size={14} />
    </button>
{/snippet}
{#snippet pager()}
    <CursorPager {pages} count={pings.length} bind:pageSize={pages.pageSize} />
{/snippet}

<div class="space-y-4">
    {#if machine && several}
        <div>{@render chip(machine, () => pick(""))}</div>
    {/if}

    <CheckInHero {checkIn} {machine} {orgId} {canEdit} {now} {onChanged} {onSetSchedule} />

    {#if onSchedule}
        <Strips {checkIn} {machine} {slot} {now} onMachine={pick} onSlot={pickSlot} />
    {/if}

    {#if (several && !machine && checkIn.machineList.length > 20) || slotAt}
        <div class="flex flex-wrap items-center gap-2">
            {#if !machine && checkIn.machineList.length > 20}
                <Input
                    type="search"
                    list="checkin-machines"
                    placeholder="Find a machine"
                    aria-label="Find a machine"
                    autocomplete="off"
                    oninput={(e) => {
                        const v = e.currentTarget.value;
                        if (v && checkIn.machineList.some((m) => m.machine === v)) pick(v);
                    }}
                />
                <datalist id="checkin-machines">
                    {#each checkIn.machineList as m (m.machine)}<option value={m.machine}
                        ></option>{/each}
                </datalist>
            {/if}
            {#if slotAt}{@render chip(dayTime(slotAt, now), () => pickSlot(-1))}{/if}
        </div>
    {/if}

    <DataGrid
        columns={[
            { key: "at", label: "Time", width: "180px", render: timeCell },
            ...(several && !machine
                ? [{ key: "machine", label: "Machine", render: machineCell }]
                : []),
            { key: "exitCode", label: "Result", render: resultCell },
        ]}
        data={pings}
        {loading}
        footer={pagerVisible(pages, pings.length) ? pager : undefined}
        emptyMessage="No pings."
    />
</div>
