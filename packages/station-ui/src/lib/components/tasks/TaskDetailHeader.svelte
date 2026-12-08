<script lang="ts">
    import { alreadyReported, taskRef } from "@runwisp/station-common";
    import { toast } from "@runwisp/ui/utils/toast.svelte.js";
    import { extractErrorMessage } from "@runwisp/ui/utils/error.js";
    import {
        CalendarClock,
        Clock,
        Infinity as InfinityIcon,
        Play,
        Power,
        PowerOff,
        Zap,
    } from "@lucide/svelte";
    import { Alert, LinkButton } from "@runwisp/ui";
    import EntityDetailHeader from "../EntityDetailHeader.svelte";
    import TrashedTaskBanner from "./TrashedTaskBanner.svelte";
    import ServiceControls from "./ServiceControls.svelte";
    import { MANUAL_TRIGGER_OFF, type serviceListState } from "./status-display.js";
    import type { ServiceControlAction, ServiceStatus, Task, TaskRunner } from "./types.js";

    let {
        task,
        serviceStatus,
        serviceState,
        lastRunText,
        nextRunText,
        nextRunClock,
        dirty,
        saving,
        onSave,
        onRunNow,
        runningNow,
        onSetEnabled,
        onDelete,
        onServiceControl,
        serviceControlActions,
        onRefreshServiceStatus,
        runner,
        serviceInFlight = $bindable(null),
    }: {
        task: Task;
        /** The service's latest status; null when none is on hand. */
        serviceStatus: ServiceStatus | null;
        serviceState: ReturnType<typeof serviceListState>;
        lastRunText: string;
        nextRunText: string;
        nextRunClock: string;
        /** Unsaved edits the viewer may save. */
        dirty: boolean;
        saving: boolean;
        onSave: () => void;
        onRunNow?: () => void;
        runningNow: boolean;
        onSetEnabled?: (enabled: boolean) => Promise<void>;
        onDelete?: (id: string) => Promise<void>;
        onServiceControl?: (action: ServiceControlAction) => Promise<boolean>;
        serviceControlActions?: ServiceControlAction[];
        onRefreshServiceStatus?: () => void;
        /** The task's runner, when known; an offline one gets a warning. */
        runner?: TaskRunner;
        serviceInFlight?: ServiceControlAction | null;
    } = $props();

    const isService = $derived(task.kind === "service");
    const noun = $derived(isService ? "Service" : "Task");
    const fromToml = $derived(task.source === "toml");
    const trashed = $derived(task.deletedAt != null);
    const runnerOffline = $derived(runner?.online === false);
    // stationDispatch is only known once a daemon has connected.
    const neverConnected = $derived(runnerOffline && runner?.stationDispatch == null);

    const SERVICE_PENDING: Record<ServiceControlAction, string> = {
        start: "Starting…",
        stop: "Stopping…",
        restart: "Restarting…",
    };

    let togglingEnabled = $state(false);
    async function toggleEnabled() {
        if (!onSetEnabled || togglingEnabled) return;
        togglingEnabled = true;
        try {
            await onSetEnabled(!task.enabled);
            toast.success(`${noun} ${task.enabled ? "enabled" : "disabled"}`);
        } catch (err) {
            if (!alreadyReported(err))
                toast.error(extractErrorMessage(err, "Failed to update the task"));
        } finally {
            togglingEnabled = false;
        }
    }
</script>

<EntityDetailHeader
    title={task.displayName}
    titlePrefix="{task.runnerId}/"
    titlePrefixHref="/runners/{task.runnerId}"
    breadcrumbItems={[
        { label: "Tasks & Services", href: "/tasks" },
        { label: taskRef(task.runnerId, task.displayName) },
    ]}
    icon={isService ? InfinityIcon : task.scheduleSummary ? CalendarClock : Zap}
    meta={[
        ...(isService
            ? [
                  serviceInFlight
                      ? {
                            type: "status" as const,
                            label: SERVICE_PENDING[serviceInFlight],
                            variant: "running" as const,
                        }
                      : {
                            type: "status" as const,
                            label: serviceState.label,
                            variant: serviceState.statusVariant,
                        },
              ]
            : []),
        ...(isService && task.desiredState === "stopped"
            ? [{ type: "badge" as const, label: "Stopped by hand", variant: "default" as const }]
            : []),
        fromToml
            ? { type: "badge", label: "runwisp.toml", variant: "info" }
            : { type: "badge", label: "Station" },
        ...(task.enabled
            ? []
            : [{ type: "badge" as const, label: "Disabled", variant: "default" as const }]),
        ...(lastRunText && !isService ? [{ label: `Last run: ${lastRunText}`, icon: Clock }] : []),
        ...(nextRunText && !isService
            ? [{ label: `Next run: ${nextRunText} (${nextRunClock})`, icon: CalendarClock }]
            : []),
    ]}
    secondaryAction={isService || !onRunNow
        ? undefined
        : {
              label: dirty ? "Save & run" : "Run now",
              icon: Play,
              onClick: onRunNow,
              loading: runningNow,
              disabled: trashed || task.manualTrigger === false,
              title: trashed
                  ? "This task was removed from the runner's runwisp.toml"
                  : task.manualTrigger === false
                    ? MANUAL_TRIGGER_OFF
                    : task.enabled
                      ? undefined
                      : "Disabled: only manual runs start it",
          }}
    dropdownActions={onSetEnabled && !trashed
        ? [
              {
                  label: `${task.enabled ? "Disable" : "Enable"} ${noun.toLowerCase()}`,
                  icon: task.enabled ? PowerOff : Power,
                  onClick: toggleEnabled,
                  disabled: togglingEnabled,
              },
          ]
        : []}
    deleteAction={onDelete && {
        label: trashed ? "Delete permanently" : `Delete ${noun.toLowerCase()}`,
        modalTitle: trashed ? "Delete permanently?" : `Delete ${noun.toLowerCase()}?`,
        modalDescription: isService
            ? `Delete ${taskRef(task.runnerId, task.name)} and its runs? Its instances stop. This can't be undone.`
            : `Delete ${taskRef(task.runnerId, task.name)}, with its schedules and runs? This can't be undone.`,
        onDelete: () => onDelete?.(task.id),
        disabled: fromToml && !trashed,
        disabledReason:
            "Defined in the runner's runwisp.toml. Disable it instead, or remove it from the TOML.",
    }}
    primaryAction={dirty
        ? { label: "Save changes", onClick: onSave, loading: saving, shortcut: true, dot: true }
        : undefined}
>
    {#snippet actions()}
        {#if isService && onServiceControl && !trashed}
            <ServiceControls
                status={serviceStatus}
                desiredState={task.desiredState}
                onControl={onServiceControl}
                allowed={serviceControlActions}
                onRefresh={onRefreshServiceStatus}
                serviceName={task.displayName}
                disabledReason={task.enabled ? undefined : "Enable the service to start it"}
                lockedReason={task.manualTrigger === false ? MANUAL_TRIGGER_OFF : undefined}
                size="sm"
                bind:inFlight={serviceInFlight}
            />
        {/if}
    {/snippet}
</EntityDetailHeader>

{#if task.deletedAt}
    <TrashedTaskBanner deletedAt={task.deletedAt} />
{:else if runnerOffline}
    <Alert
        variant="warning"
        title={neverConnected
            ? `${task.runnerId} hasn't connected yet`
            : `${task.runnerId} is offline`}
    >
        {isService
            ? "The service's state is unknown until the runner connects."
            : "Runs wait in the queue and start once the runner connects."}
        {#snippet actions()}
            <LinkButton variant="secondary" size="sm" href="/runners/{task.runnerId}">
                {neverConnected ? "Connect it" : "Open runner"}
            </LinkButton>
        {/snippet}
    </Alert>
{/if}
