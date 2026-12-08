<!-- A service's Start / Restart / Stop, for page headers: only the actions
     that make sense for its state show, stop and restart ask first, and a
     sent action stays busy until a snapshot shows the daemon did it. -->
<script lang="ts">
    import { Button, AlertDialog, Dropdown } from "@runwisp/ui";
    import type { Component } from "svelte";
    import { alreadyReported } from "@runwisp/station-common";
    import { Play, Square, RotateCw, Ellipsis } from "@lucide/svelte";
    import { toast } from "@runwisp/ui/utils/toast.svelte.js";
    import { extractErrorMessage } from "@runwisp/ui/utils/error.js";
    import { serviceActions } from "./status-display.js";
    import type { ServiceStatus, ServiceControlAction, ServiceDesiredState } from "./types.js";

    interface Props {
        /** Latest supervisor snapshot, or null when none is on hand. */
        status?: ServiceStatus | null;
        /** The Station's durable wish: "stopped" once stopped by hand. */
        desiredState?: ServiceDesiredState;
        /** Fire an action; resolves to whether the runner took delivery. */
        onControl: (action: ServiceControlAction) => Promise<boolean>;
        /** The actions the viewer may fire (each needs its own permission); all by default. */
        allowed?: ServiceControlAction[];
        /** Re-fetch the snapshot after an action (the stream pushes the rest). */
        onRefresh?: () => void;
        /** The service's name, for the confirmations. */
        serviceName?: string;
        /** Set when Start and Restart can't apply, e.g. a disabled service. */
        disabledReason?: string;
        /** Set when no action can apply, Stop included. */
        lockedReason?: string;
        /** The action in flight, until the snapshot shows it landed. */
        inFlight?: ServiceControlAction | null;
        /** "Stop service" rather than "Stop", where the page is about a run. */
        noun?: string;
        size?: "sm" | "md";
        /**
         * One button, the rest in a menu (with `more` after them): a run
         * page's header, where the service's controls aren't the subject.
         */
        compact?: boolean;
        more?: { label: string; icon?: Component; onClick: () => void; danger?: boolean }[];
    }

    let {
        status = null,
        desiredState,
        onControl,
        allowed = ["start", "stop", "restart"],
        onRefresh,
        serviceName,
        disabledReason,
        lockedReason,
        inFlight = $bindable(null),
        noun,
        size = "md",
        compact = false,
        more = [],
    }: Props = $props();

    let busy = $state<ServiceControlAction | null>(null);

    // Stop and restart interrupt a running service, so they ask first.
    let confirmAction = $state<"stop" | "restart">("stop");
    let confirmOpen = $state(false);
    function ask(action: "stop" | "restart") {
        confirmAction = action;
        confirmOpen = true;
    }
    const name = $derived(serviceName ?? "this service");

    // The 202 only means the station forwarded the action. Keep the button busy
    // until a snapshot shows the daemon did it, so the header never offers
    // Start on a service that is already starting. The baseline is the newest
    // instance start before the click, on the daemon's clock, so a skewed
    // browser clock can't hold it busy.
    let pending = $state<{ action: ServiceControlAction; startedBefore: number } | null>(null);
    const settled = $derived.by(() => {
        if (!pending || !status) return false;
        if (pending.action === "stop") return status.state === "stopped";
        if (status.runningInstances === 0) return false;
        if (pending.action === "start") return true;
        const before = pending.startedBefore;
        return status.instances.every(
            // No startedAt to compare (older daemon): running is the best signal.
            (i) => i.state !== "running" || !i.startedAt || i.startedAt.getTime() > before,
        );
    });
    $effect(() => {
        if (settled) pending = null;
    });
    // A daemon that never confirms (crashed on start, went offline) must not
    // leave the controls busy for good; the snapshot shows what happened.
    $effect(() => {
        if (!pending) return;
        const t = setTimeout(() => (pending = null), 15_000);
        return () => clearTimeout(t);
    });
    $effect(() => {
        inFlight = busy ?? pending?.action ?? null;
    });

    async function control(action: ServiceControlAction) {
        if (inFlight) return;
        busy = action;
        const startedBefore = Math.max(
            0,
            ...(status?.instances ?? []).map((i) => i.startedAt?.getTime() ?? 0),
        );
        try {
            const delivered = await onControl(action);
            if (delivered) {
                // No toast: the header's status shows the action land.
                pending = { action, startedBefore };
            } else {
                // No live, capable daemon: the wish is stored, nothing was sent.
                toast.warning(
                    `The runner is offline or too old, so the ${action} wasn't sent. The service follows it once the runner reconnects.`,
                );
            }
        } catch (err) {
            if (!alreadyReported(err))
                toast.error(extractErrorMessage(err, `Failed to ${action} the service`));
        } finally {
            busy = null;
            onRefresh?.();
        }
    }

    // While an action is in flight the set is frozen, so the clicked button
    // keeps its spinner even as the snapshot passes through other states.
    let frozen = $state<ServiceControlAction[] | null>(null);
    const live = $derived(serviceActions(status, desiredState));
    $effect(() => {
        if (inFlight && !frozen) frozen = live;
        else if (!inFlight) frozen = null;
    });
    const actions = $derived((frozen ?? live).filter((a) => allowed.includes(a)));

    const BUTTONS = {
        start: { label: "Start", icon: Play, variant: "secondary" },
        restart: { label: "Restart", icon: RotateCw, variant: "secondary" },
        stop: { label: "Stop", icon: Square, variant: "secondary" },
    } as const;
    // Stop with nothing up (a crash loop, a fatal service) only records that it
    // should stay down; next to Start, a plain "Stop" reads as a contradiction.
    const idle = $derived(!!status && status.runningInstances === 0);
    function label(action: ServiceControlAction): string {
        if (action === "stop" && idle) return noun ? `Keep ${noun} stopped` : "Keep stopped";
        return noun ? `${BUTTONS[action].label} ${noun}` : BUTTONS[action].label;
    }
</script>

{#snippet button(action: ServiceControlAction)}
    {@const b = BUTTONS[action]}
    {@const reason = lockedReason ?? (action !== "stop" ? disabledReason : undefined)}
    {@const blocked = !!reason}
    <Button
        variant={compact && idle && action === "start" ? "primary" : b.variant}
        {size}
        onclick={() => (action === "start" ? control("start") : ask(action))}
        loading={inFlight === action}
        disabled={!!inFlight || blocked}
        title={reason}
    >
        {#snippet icon()}
            <b.icon size={size === "sm" ? 14 : 16} strokeWidth={2} />
        {/snippet}
        {label(action)}
    </Button>
{/snippet}

{#if compact}
    {@const rest = actions.slice(1)}
    {#if actions[0]}{@render button(actions[0])}{/if}
    {#if rest.length || more.length}
        <Dropdown
            triggerLabel="More actions"
            items={[
                ...rest.map((action) => {
                    const reason = lockedReason ?? (action !== "stop" ? disabledReason : undefined);
                    return {
                        label: label(action),
                        icon: BUTTONS[action].icon,
                        disabled: !!inFlight || !!reason,
                        title: reason,
                        onClick: () => (action === "start" ? control("start") : ask(action)),
                    };
                }),
                ...more,
            ]}
        >
            {#snippet trigger()}<Ellipsis size={16} />{/snippet}
        </Dropdown>
    {/if}
{:else}
    {#each actions as action (action)}{@render button(action)}{/each}
{/if}

<AlertDialog
    bind:open={confirmOpen}
    title={confirmAction === "stop" ? `Stop ${name}?` : `Restart ${name}?`}
    description={confirmAction === "stop"
        ? "Every instance stops, and the service stays down until you start it again."
        : "Every instance stops and starts again, each as a new run. Work in progress is interrupted."}
    confirmLabel={confirmAction === "stop" ? "Stop" : "Restart"}
    confirmVariant={confirmAction === "stop" ? "danger" : "primary"}
    onConfirm={() => control(confirmAction)}
/>
