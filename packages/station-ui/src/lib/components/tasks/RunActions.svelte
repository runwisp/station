<script lang="ts">
    import { Ellipsis, RotateCcw, RotateCw, Square, Trash } from "@lucide/svelte";
    import { Button, Dropdown } from "@runwisp/ui";
    import ServiceControls from "./ServiceControls.svelte";
    import type { RunStory } from "./run-story.js";
    import { MANUAL_TRIGGER_OFF, serviceActions } from "./status-display.js";
    import type { ServiceControlAction, ServiceDesiredState, ServiceStatus } from "./types.js";

    // A run page's header buttons: the service's controls on an instance run,
    // then Stop, Rerun and, for one instance, Restart.
    let {
        story,
        isServiceRun,
        service,
        taskName,
        canStop,
        canRerun,
        rerunning,
        rerunBlocked,
        onStop,
        onRerun,
        onDelete,
    }: {
        story: RunStory;
        isServiceRun: boolean;
        service: {
            status: ServiceStatus | null;
            desiredState?: ServiceDesiredState;
            enabled: boolean;
            manualTrigger?: boolean;
            onControl?: (action: ServiceControlAction) => Promise<boolean>;
            allowed?: ServiceControlAction[];
            onRefresh?: () => void;
        } | null;
        taskName: string;
        /** The run's own stop, which on an instance run restarts it. */
        canStop: boolean;
        canRerun: boolean;
        rerunning: boolean;
        rerunBlocked: string | null;
        /** Asks to stop (or restart) the run. */
        onStop: () => void;
        onRerun: () => void;
        /** Moves the run to the trash, straight away as the runs list does (Undo in its toast). */
        onDelete?: () => void;
    } = $props();

    // Restarting one instance is the run's stop. It goes in the menu, and
    // isn't offered at all when the header's Restart already does just that.
    const restartsWholeService = $derived(
        !!service?.onControl &&
            (service.allowed?.includes("restart") ?? true) &&
            service.status?.desiredInstances === 1 &&
            serviceActions(service.status, service.desiredState).includes("restart"),
    );
    const restartRun = $derived(
        canStop && isServiceRun && !restartsWholeService
            ? [{ label: "Restart this run", icon: RotateCw, onClick: onStop }]
            : [],
    );
    const menu = $derived([
        ...restartRun,
        ...(onDelete
            ? [{ label: "Delete run", icon: Trash, onClick: onDelete, danger: true }]
            : []),
    ]);
</script>

{#snippet stopIcon()}<Square size={14} />{/snippet}
{#snippet rerunIcon()}<RotateCcw size={14} />{/snippet}

{#if isServiceRun && service?.onControl}
    <ServiceControls
        status={service.status}
        desiredState={service.desiredState}
        onControl={service.onControl}
        allowed={service.allowed}
        onRefresh={service.onRefresh}
        serviceName={taskName}
        noun="service"
        size="sm"
        compact
        more={menu}
        disabledReason={service.enabled ? undefined : "Enable the service to start it"}
        lockedReason={service.manualTrigger === false ? MANUAL_TRIGGER_OFF : undefined}
    />
{/if}
<!-- A waiting run's panel offers Cancel itself. -->
{#if canStop && !isServiceRun && story.body !== "waiting"}
    <Button variant="secondary" size="sm" icon={stopIcon} onclick={onStop}
        >{story.stop?.label}</Button
    >
{/if}
{#if canRerun && story.body !== "never-ran"}
    <Button
        size="sm"
        variant={story.stop ? "secondary" : "primary"}
        icon={rerunIcon}
        loading={rerunning}
        disabled={!!rerunBlocked}
        title={rerunBlocked ?? "Start a new run of this task with the same input"}
        onclick={onRerun}>Rerun</Button
    >
{/if}
{#if menu.length && !(isServiceRun && service?.onControl)}
    <Dropdown items={menu} triggerLabel="More actions">
        {#snippet trigger()}<Ellipsis size={16} />{/snippet}
    </Dropdown>
{/if}
