<!-- What a check-in's page says first: what needs attention, or what it still
     needs from the user. Nothing when all is on time. -->
<script lang="ts">
    import type { Snippet } from "svelte";
    import { Button, LinkButton } from "@runwisp/ui";
    import { formatRelativeTime, formatTimeHM } from "@runwisp/ui/utils/format.js";
    import { plural } from "@runwisp/station-common";
    import { apiClient } from "#lib/api/client.js";
    import { toastError, unwrap, unwrapVoid } from "#lib/api/errors.js";
    import { patchCheckIn } from "./api.js";
    import {
        dayTime,
        isBad,
        lasted,
        machineHref,
        STATES,
        type CheckInDetail,
        type Machine,
    } from "./checkins.js";
    import { browserZone, rhythm, scheduleText } from "./schedule.js";

    let {
        checkIn,
        machine,
        orgId,
        canEdit,
        now,
        onChanged,
        onSetSchedule,
    }: {
        checkIn: CheckInDetail;
        /** The machine the page is filtered to. */
        machine: string;
        orgId: string;
        canEdit: boolean;
        now: Date;
        onChanged: () => Promise<void>;
        onSetSchedule: () => void;
    } = $props();

    const SHOWN = 5;
    const machines = $derived(
        machine ? checkIn.machineList.filter((m) => m.machine === machine) : checkIn.machineList,
    );
    const several = $derived(checkIn.machineList.length > 1);
    const down = $derived(machines.filter((m) => m.down));
    const bad = $derived(machines.filter((m) => !m.down && isBad(m.state)));
    const missed = $derived(bad.filter((m) => m.state === "missed").map((m) => m.machine));

    let busy = $state(false);
    async function act(what: () => Promise<unknown>, failure: string) {
        busy = true;
        try {
            await what();
            await onChanged();
        } catch (err) {
            toastError(err, failure);
        } finally {
            busy = false;
        }
    }
    const patch = (body: Parameters<typeof patchCheckIn>[2]) => () =>
        act(() => patchCheckIn(orgId, checkIn.name, body), "Couldn't save the check-in.");
    const remove = () =>
        act(
            async () =>
                unwrapVoid(
                    await apiClient.POST("/api/v1/orgs/{orgId}/check-ins/{name}/remove-machines", {
                        params: { path: { orgId, name: checkIn.name } },
                        body: { machines: missed },
                    }),
                ),
            "Couldn't remove the machines.",
        );

    // A ping that came, but later than allowed: the job may just take longer.
    const over = $derived(
        checkIn.state === "disabled" || checkIn.state === "no_schedule"
            ? undefined
            : machines.find(
                  (m) => m.state === "ok" && m.lastLateSeconds > checkIn.allowedLateSeconds,
              ),
    );
    const allow = $derived.by(() => {
        const s = over?.lastLateSeconds ?? 0;
        const step = s < 3600 ? 300 : 3600;
        return Math.min(Math.ceil(s / step) * step, 7 * 86_400);
    });
    const after = (m: Machine, seconds: number) =>
        new Date(Date.parse(m.lastPingAt) - (m.lastLateSeconds - seconds) * 1000);

    // Without a schedule: the one the latest machine's pings already keep to.
    // Offered, never applied.
    let offer = $state("");
    const from = $derived(checkIn.state === "no_schedule" ? checkIn.lastMachine : null);
    $effect(() => {
        if (from === null || !canEdit) return;
        let stale = false;
        apiClient
            .GET("/api/v1/orgs/{orgId}/check-ins/{name}/pings", {
                params: {
                    path: { orgId, name: checkIn.name },
                    query: { machine: from || undefined, limit: 50 },
                },
            })
            .then((res) => {
                if (!stale) offer = rhythm(unwrap(res).pings);
            })
            .catch(() => {}); // only an offer
        return () => (stale = true);
    });

    const cause = (m: Machine) =>
        m.state === "failed"
            ? `exit code ${m.lastExitCode}, ${formatRelativeTime(m.lastPingAt, now)}`
            : `no ping since ${dayTime(m.lastPingAt, now)}`;
    const lower = (s: string) => s.charAt(0).toLowerCase() + s.slice(1);
    const upper = (s: string) => s.charAt(0).toUpperCase() + s.slice(1);
</script>

{#snippet bar(tone: string, text: Snippet, actions?: Snippet)}
    <div class="flex flex-wrap items-center gap-x-4 gap-y-2 rounded-[3px] py-2 pr-2 pl-4 {tone}">
        <div class="min-w-[min(100%,16rem)] flex-1 py-1 text-sm">{@render text()}</div>
        {#if actions}<div class="flex flex-wrap gap-2">{@render actions()}</div>{/if}
    </div>
{/snippet}

{#snippet disabledText()}
    <span class="font-medium text-on-surface">Disabled</span>
    <span class="text-on-surface-muted">· no alerts</span>
{/snippet}
{#snippet enable()}
    <Button size="sm" variant="primary" loading={busy} onclick={patch({ disabled: false })}
        >Enable</Button
    >
{/snippet}

{#snippet noScheduleText()}
    <span class="font-medium text-on-surface">No schedule</span>
    <span class="text-on-surface-muted"
        >· {offer ? `pings come ${lower(scheduleText(offer))}` : "only failures alert"}</span
    >
{/snippet}
{#snippet setSchedule()}
    {#if offer}
        <Button
            size="sm"
            variant="primary"
            loading={busy}
            onclick={patch({ cron: offer, timezone: browserZone() })}
            >Expect them {lower(scheduleText(offer))}</Button
        >
    {/if}
    <Button size="sm" variant={offer ? "secondary" : "primary"} onclick={onSetSchedule}
        >Set schedule</Button
    >
{/snippet}

{#snippet connectedText()}
    <span class="font-medium text-on-surface">Connected</span>
    {#if checkIn.nextAt}
        <span class="text-on-surface-muted"
            >· first scheduled ping due {dayTime(checkIn.nextAt, now)}</span
        >
    {/if}
{/snippet}

{#snippet overText()}
    {#if over}
        <span class="font-medium text-on-surface">
            Last ping{several && over.machine ? ` from ${over.machine}` : ""} came {lasted(
                over.lastLateSeconds,
            )} after {formatTimeHM(after(over, 0))}
        </span>
        <span class="text-on-surface-muted"
            >· alerted at {formatTimeHM(after(over, checkIn.allowedLateSeconds))}</span
        >
    {/if}
{/snippet}
{#snippet allowIt()}
    <Button size="sm" variant="secondary" loading={busy} onclick={patch({ lateSeconds: allow })}
        >Allow {lasted(allow)}</Button
    >
{/snippet}

{#if checkIn.state === "disabled"}
    {@render bar("bevel-neutral", disabledText, canEdit ? enable : undefined)}
{:else if checkIn.state === "no_schedule"}
    {@render bar("bevel-neutral", noScheduleText, canEdit ? setSchedule : undefined)}
{:else if checkIn.state === "connected"}
    {@render bar("bevel-neutral", connectedText)}
{/if}

{#if checkIn.state !== "disabled"}
    {#if bad.length > 0}
        <div class="rounded-[3px] p-4 bevel-danger-soft-text" role="status">
            <p class="text-sm font-medium text-on-surface">
                {#if bad.length > 1}
                    {bad.length} machines need attention
                {:else}
                    {STATES[bad[0].state].label}{several && bad[0].machine
                        ? ` on ${bad[0].machine}`
                        : ""}
                {/if}
            </p>
            <ul class="mt-1 space-y-0.5 text-sm text-danger-soft-text">
                {#if bad.length === 1}
                    <li>{upper(cause(bad[0]))}</li>
                {:else}
                    {#each bad.slice(0, SHOWN) as m (m.machine)}
                        <li>
                            <span class="font-mono font-medium text-on-surface"
                                >{m.machine || "Not named"}</span
                            >
                            · {cause(m)}
                        </li>
                    {/each}
                    {#if bad.length > SHOWN}
                        <li class="text-on-surface-muted">+{bad.length - SHOWN} more</li>
                    {/if}
                {/if}
            </ul>
            {#if canEdit && several && missed.length > 0}
                <!-- No confirm: their next ping brings them back. -->
                <Button class="mt-3" size="sm" variant="secondary" loading={busy} onclick={remove}
                    >Remove {missed.length === 1
                        ? missed[0] || "it"
                        : plural(missed.length, "missed machine")}</Button
                >
            {/if}
        </div>
    {/if}

    {#if down.length === 1}
        {@const m = down[0]}
        {#snippet downText()}
            <span class="font-medium text-on-surface"
                ><span class="font-mono">{m.machine}</span> stopped pinging</span
            >
            <span class="text-on-surface-muted"
                >· last ping {formatRelativeTime(m.lastPingAt, now)}</span
            >
        {/snippet}
        {#snippet downLink()}
            <LinkButton size="sm" variant="secondary" href={machineHref(m.machine)}
                >Show its check-ins</LinkButton
            >
        {/snippet}
        {@render bar("bevel-danger-soft-text", downText, downLink)}
    {:else if down.length > 1}
        <div class="rounded-[3px] p-4 bevel-danger-soft-text" role="status">
            <p class="text-sm font-medium text-on-surface">
                {down.length} machines stopped pinging
            </p>
            <ul class="mt-1 space-y-0.5 text-sm text-danger-soft-text">
                {#each down.slice(0, SHOWN) as m (m.machine)}
                    <li>
                        <a
                            href={machineHref(m.machine)}
                            class="font-mono font-medium text-on-surface hover:underline"
                            >{m.machine}</a
                        >
                        · last ping {formatRelativeTime(m.lastPingAt, now)}
                    </li>
                {/each}
                {#if down.length > SHOWN}
                    <li class="text-on-surface-muted">+{down.length - SHOWN} more</li>
                {/if}
            </ul>
        </div>
    {/if}

    {#if over}{@render bar("bevel-neutral", overText, canEdit ? allowIt : undefined)}{/if}
{/if}
