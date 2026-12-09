<script lang="ts">
    import type { Component, Snippet } from "svelte";
    import { Card } from "@runwisp/ui";
    import PageTabs from "../PageTabs.svelte";
    import {
        Bell,
        CalendarClock,
        History,
        FileCode,
        SlidersHorizontal,
        RotateCcwClock,
        Radio,
    } from "@lucide/svelte";
    import type { CursorPages } from "../../utils/cursor-pages.svelte.js";
    import type { FetchLogsFn, LogEvent } from "@runwisp/ui/log-console/types.js";
    import RunHistory from "./RunHistory.svelte";
    import TaskLiveLog from "./TaskLiveLog.svelte";
    import TaskEditTab from "./TaskEditTab.svelte";
    import ServiceStatusPanel from "./ServiceStatusPanel.svelte";
    import type { pickTaskEditFields } from "./task-detail-state.js";
    import type {
        Task,
        TaskRunner,
        TaskRun,
        TaskSchedule,
        RunQuery,
        RunBulkOp,
        TaskTrigger,
        ServiceStatus,
    } from "./types.js";

    // The task detail page's tab strip and the tab on screen.
    let {
        activeTab = $bindable(),
        onTabChange,
        liveLog = $bindable(null),
        showLive,
        showRunner = false,
        isService,
        isServiceForm,
        dirty,
        notifications,
        changes,
        liveRun,
        liveFetchLogs,
        onRunClick,
        serviceStatus,
        serviceStatusAvailable,
        runnerOffline,
        serviceBusy,
        runHref,
        runs,
        runPages,
        runsLoading,
        runsInitialQuery,
        onRunsQueryChange,
        onRunsBulk,
        runsBulkOps,
        runsEmptyHint,
        runStats = [],
        loaded,
        form = $bindable(),
        schedules = $bindable(),
        task,
        runners,
        readonly,
        triggers,
        triggerTargets,
        onSearchTriggerTargets,
        onTriggersChange,
    }: {
        activeTab: string;
        onTabChange?: (tabId: string) => void;
        liveLog?: { onStream: (event: LogEvent) => void; reset: () => void } | null;
        showLive: boolean;
        /** A Runner column in the runs, for one task's runs across its runners. */
        showRunner?: boolean;
        isService: boolean;
        isServiceForm: boolean;
        /** Unsaved edits per editor tab, for the tab dots. */
        dirty: { definition: boolean; scheduling: boolean; runtime: boolean };
        notifications?: Snippet;
        changes?: Snippet;
        liveRun?: TaskRun | null;
        liveFetchLogs?: FetchLogsFn;
        onRunClick?: (run: TaskRun) => void;
        serviceStatus: ServiceStatus | null;
        serviceStatusAvailable: boolean;
        runnerOffline: boolean;
        serviceBusy: boolean;
        runHref?: (runId: string) => string;
        runs: TaskRun[];
        runPages: CursorPages;
        runsLoading: boolean;
        runsInitialQuery?: RunQuery;
        onRunsQueryChange?: (query: RunQuery) => void;
        onRunsBulk?: (op: RunBulkOp, ids: string[]) => Promise<void>;
        runsBulkOps?: RunBulkOp[];
        runsEmptyHint: string;
        /** How the runs go: last, next, lately. Over the runs list. */
        runStats?: { label: string; icon: Component; title?: string }[];
        /** The form has loaded; the editors bind to its fields. */
        loaded: boolean;
        form: ReturnType<typeof pickTaskEditFields>;
        schedules: TaskSchedule[];
        task: Task;
        runners: TaskRunner[];
        readonly: boolean;
        triggers: TaskTrigger[];
        triggerTargets: { id: string; name: string }[];
        onSearchTriggerTargets?: (query: string) => void;
        onTriggersChange?: (triggers: TaskTrigger[]) => Promise<void>;
    } = $props();
</script>

<PageTabs
    tabs={[
        ...(showLive ? [{ id: "live", label: "Live", icon: Radio }] : []),
        { id: "history", label: "Runs", icon: RotateCcwClock },
        { id: "definition", label: "Definition", icon: FileCode, dirty: dirty.definition },
        ...(isServiceForm
            ? []
            : [
                  {
                      id: "scheduling",
                      label: "Scheduling",
                      icon: CalendarClock,
                      dirty: dirty.scheduling,
                  },
              ]),
        { id: "runtime", label: "Settings", icon: SlidersHorizontal, dirty: dirty.runtime },
        ...(notifications ? [{ id: "notifications", label: "Notifications", icon: Bell }] : []),
        ...(changes ? [{ id: "changes", label: "Changes", icon: History }] : []),
    ]}
    bind:activeTab
    onChange={onTabChange}
    class="w-full"
>
    {#snippet children(tabId)}
        <div>
            {#if tabId === "live"}
                <TaskLiveLog
                    bind:this={liveLog}
                    run={liveRun}
                    fetchLogs={liveFetchLogs}
                    {onRunClick}
                />
            {:else if tabId === "history"}
                {#if isService}
                    <div class="mb-5">
                        <ServiceStatusPanel
                            status={serviceStatus}
                            available={serviceStatusAvailable}
                            {runnerOffline}
                            busy={serviceBusy}
                            {runHref}
                        />
                    </div>
                {/if}
                {#if runStats.length > 0}
                    <ul
                        class="text-on-surface-muted mb-3 flex flex-wrap gap-x-5 gap-y-1 px-1 text-[13px]"
                        aria-label="Run stats"
                    >
                        {#each runStats as stat (stat.label)}
                            <li class="inline-flex items-center gap-1.5" title={stat.title}>
                                <stat.icon size={13} class="text-on-surface-faint shrink-0" />
                                {stat.label}
                            </li>
                        {/each}
                    </ul>
                {/if}
                <Card padding="none">
                    <RunHistory
                        {runs}
                        pages={runPages}
                        loading={runsLoading}
                        initialQuery={runsInitialQuery}
                        onQueryChange={onRunsQueryChange}
                        onRowClick={onRunClick}
                        onBulk={onRunsBulk}
                        bulkOps={runsBulkOps}
                        service={isService}
                        {showRunner}
                        emptyHint={runsEmptyHint}
                    />
                </Card>
            {:else if tabId === "notifications"}
                {@render notifications?.()}
            {:else if tabId === "changes"}
                {@render changes?.()}
            {:else if !loaded}
                <!-- The form fills in from an effect after the first render;
                     the editors below bind to its fields, so wait for it
                     (matters when ?tab= opens straight onto one). -->
            {:else}
                <TaskEditTab
                    {tabId}
                    bind:form
                    bind:schedules
                    {task}
                    {runners}
                    {readonly}
                    {triggers}
                    {triggerTargets}
                    {onSearchTriggerTargets}
                    {onTriggersChange}
                />
            {/if}
        </div>
    {/snippet}
</PageTabs>
