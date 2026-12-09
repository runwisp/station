<script lang="ts">
    import { alreadyReported, taskRef } from "@runwisp/station-common";
    import { toast } from "@runwisp/ui/utils/toast.svelte.js";
    import { extractErrorMessage } from "@runwisp/ui/utils/error.js";
    import {
        Activity,
        CalendarClock,
        Clock,
        Copy,
        Infinity as InfinityIcon,
        Play,
        Plus,
        Power,
        PowerOff,
        TriangleAlert,
        Zap,
    } from "@lucide/svelte";
    import { LinkButton } from "@runwisp/ui";
    import EntityDetailHeader from "../EntityDetailHeader.svelte";
    import TrashedTaskBanner from "./TrashedTaskBanner.svelte";
    import ServiceControls from "./ServiceControls.svelte";
    import { MANUAL_TRIGGER_OFF, type serviceListState } from "./status-display.js";
    import TaskRunnerPicker from "./TaskRunnerPicker.svelte";
    import { runnerNames } from "./overrides.js";
    import type {
        RunnerScope,
        TaskCopy,
        ServiceControlAction,
        ServiceStatus,
        Task,
        TaskRunner,
    } from "./types.js";

    let {
        task,
        serviceStatus,
        serviceState,
        lastRunText,
        nextRunText,
        nextRunClock,
        nextRunZoneClock = "",
        healthText = "",
        dirty,
        saving,
        onSave,
        onRunNow,
        runningNow,
        onSetEnabled,
        onDelete,
        onDuplicate,
        onServiceControl,
        serviceControlActions,
        onRefreshServiceStatus,
        runner,
        runnerScope,
        serviceInFlight = $bindable(null),
    }: {
        task: Task;
        /** The service's latest status; null when none is on hand. */
        serviceStatus: ServiceStatus | null;
        serviceState: ReturnType<typeof serviceListState>;
        lastRunText: string;
        nextRunText: string;
        nextRunClock: string;
        /** The next run's clock in its schedule's zone, when that reads differently. */
        nextRunZoneClock?: string;
        /** How the task's runs went lately (runHealthLine); "" hides it. */
        healthText?: string;
        /** Unsaved edits the viewer may save (Run now saves them first). */
        dirty: boolean;
        saving: boolean;
        /** Shows Save in the header; omit when the page has its save bar. */
        onSave?: () => void;
        onRunNow?: () => void;
        runningNow: boolean;
        onSetEnabled?: (enabled: boolean) => Promise<void>;
        onDelete?: (id: string) => Promise<void>;
        /** Opens New task as a copy of this one. */
        onDuplicate?: () => void;
        onServiceControl?: (action: ServiceControlAction) => Promise<boolean>;
        serviceControlActions?: ServiceControlAction[];
        onRefreshServiceStatus?: () => void;
        /** The task's runner, when known; an offline one gets a warning. */
        runner?: TaskRunner;
        /** Shows the runner picker in place of the runner link. */
        runnerScope?: RunnerScope;
        serviceInFlight?: ServiceControlAction | null;
    } = $props();

    const isService = $derived(task.kind === "service");
    const noun = $derived(isService ? "Service" : "Task");
    const fromToml = $derived(task.source === "toml");
    // Several runners share this task: the picker names them, not the title.
    const multi = $derived((runnerScope?.copies.length ?? 0) > 1);
    // Several runners picked: the actions apply to each. Delete removes the
    // Station copies; a runwisp.toml copy stays, as its runner's TOML defines it.
    const picked = $derived(
        runnerScope && runnerScope.selected.length > 1
            ? runnerScope.copies.filter((c) => runnerScope.selected.includes(c.runnerId))
            : null,
    );
    const pickedNames = $derived(picked ? runnerNames(picked, runnerScope!.copies.length) : "");
    const tomlKept = $derived(
        picked?.filter((c: TaskCopy) => c.source === "toml").map((c: TaskCopy) => c.runnerId) ?? [],
    );
    // Mixed on the picked runners: Enable turns on the ones that are off.
    const enabled = $derived(picked ? picked.every((c) => c.enabled !== false) : task.enabled);
    const disabledOn = $derived.by(() => {
        if (!picked) return task.enabled ? "" : "Disabled";
        const off = picked.filter((c) => c.enabled === false).map((c) => c.runnerId);
        return off.length === 0
            ? ""
            : off.length === picked.length
              ? "Disabled"
              : `Disabled on ${off.join(", ")}`;
    });
    const deleteText = $derived.by(() => {
        const what = isService
            ? " and its runs? Its instances stop."
            : ", with its schedules and runs?";
        if (!picked)
            return `Delete ${taskRef(task.runnerId, task.name)}${what} This can't be undone.`;
        const gone = picked.filter((c) => c.source !== "toml").map((c) => c.runnerId);
        const kept = tomlKept.length
            ? ` ${tomlKept.join(", ")} keep${tomlKept.length === 1 ? "s" : ""} it: ${tomlKept.length === 1 ? "its" : "their"} runwisp.toml defines it.`
            : "";
        const rest = runnerScope!.copies.length - picked.length;
        const others = rest
            ? ` It stays on the other ${rest === 1 ? "runner" : `${rest} runners`}.`
            : "";
        return `Delete ${task.name} on ${gone.join(", ")}${what} This can't be undone.${kept}${others}`;
    });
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
            await onSetEnabled(!enabled);
            toast.success(
                `${noun} ${enabled ? "disabled" : "enabled"}${picked ? ` on ${pickedNames}` : ""}`,
            );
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
    titlePrefix={multi ? undefined : `${task.runnerId}/`}
    titlePrefixHref="/runners/{task.runnerId}"
    lead={multi ? picker : undefined}
    breadcrumbItems={[
        { label: "Tasks & Services", href: "/tasks" },
        // The strip under the trail links the runner, so the trail names the task alone.
        { label: task.displayName },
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
        // Station is where a task is made by default; only a runwisp.toml
        // one is worth a badge. Several runners picked: the facts of one copy
        // (its source, last and next run) would mislead, and the runs list
        // has them per runner.
        ...(fromToml && !picked
            ? [{ type: "badge" as const, label: "runwisp.toml", variant: "info" as const }]
            : []),
        ...(disabledOn
            ? [{ type: "badge" as const, label: disabledOn, variant: "default" as const }]
            : []),
        ...(lastRunText && !isService && !picked
            ? [{ label: `Last run: ${lastRunText}`, icon: Clock }]
            : []),
        // An offline runner's schedule doesn't fire: it waits, as the tasks list says.
        ...(nextRunText && !isService && !picked
            ? [
                  runnerOffline
                      ? { label: `Waits for ${task.runnerId}`, icon: CalendarClock }
                      : {
                            label: `Next run: ${nextRunText} (${nextRunClock})`,
                            icon: CalendarClock,
                            title: nextRunZoneClock
                                ? `${nextRunZoneClock} in the schedule's time zone`
                                : undefined,
                        },
              ]
            : []),
        ...(healthText ? [{ label: healthText, icon: Activity }] : []),
    ]}
    secondaryAction={isService || !onRunNow
        ? undefined
        : {
              label: `${dirty ? "Save & run" : "Run now"}${picked ? ` on ${pickedNames}` : ""}`,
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
    dropdownActions={[
        ...(onSetEnabled && !trashed
            ? [
                  {
                      label: `${enabled ? "Disable" : "Enable"} ${picked ? `on ${pickedNames}` : noun.toLowerCase()}`,
                      icon: enabled ? PowerOff : Power,
                      onClick: toggleEnabled,
                      disabled: togglingEnabled,
                  },
              ]
            : []),
        ...(onDuplicate ? [{ label: "Duplicate", icon: Copy, onClick: onDuplicate }] : []),
        ...(runnerScope?.onAddRunner
            ? [{ label: "Add to another runner", icon: Plus, onClick: runnerScope.onAddRunner }]
            : []),
    ]}
    deleteAction={onDelete && {
        label: trashed
            ? "Delete permanently"
            : picked
              ? `Delete from ${pickedNames}`
              : `Delete ${noun.toLowerCase()}`,
        modalTitle: trashed ? "Delete permanently?" : `Delete ${noun.toLowerCase()}?`,
        modalDescription: deleteText,
        onDelete: () => onDelete?.(task.id),
        disabled: picked ? tomlKept.length === picked.length : fromToml && !trashed,
        disabledReason:
            "Defined in the runner's runwisp.toml. Disable it instead, or remove it from the TOML.",
    }}
    description={task.description}
    primaryAction={dirty && onSave
        ? {
              // On a runwisp.toml task every saved edit pins the field over the
              // file; the fields then say so, with a reset.
              label: fromToml ? "Save override" : "Save changes",
              title: fromToml
                  ? "Keeps your values over runwisp.toml until you reset them"
                  : undefined,
              onClick: onSave,
              loading: saving,
              shortcut: true,
              dot: true,
          }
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

{#snippet picker()}
    <TaskRunnerPicker scope={runnerScope!} />
{/snippet}

{#if task.deletedAt}
    <TrashedTaskBanner deletedAt={task.deletedAt} />
{:else if runnerOffline}
    <!-- One line: Alert would stack its button under the text. -->
    <div
        role="status"
        class="text-warning-soft-text bevel-warning-soft-text flex flex-wrap items-center gap-x-3 gap-y-2 rounded-[3px] py-2 pr-2 pl-4 text-sm"
    >
        <TriangleAlert size={16} class="shrink-0" />
        <p class="min-w-0 flex-1">
            <span class="text-on-surface font-semibold"
                >{neverConnected
                    ? `${task.runnerId} hasn't connected yet.`
                    : `${task.runnerId} is offline.`}</span
            >
            <span class="text-on-surface-muted">
                {isService
                    ? "The service's state is unknown until it connects."
                    : "Runs wait in the queue until it connects."}</span
            >
        </p>
        <LinkButton variant="secondary" size="sm" href="/runners/{task.runnerId}">
            {neverConnected ? "Connect it" : "Open runner"}
        </LinkButton>
    </div>
{/if}
