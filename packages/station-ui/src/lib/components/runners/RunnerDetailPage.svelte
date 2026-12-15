<script lang="ts">
    import type { CursorPages } from "../../utils/cursor-pages.svelte.js";
    import { onMount, untrack, type Snippet } from "svelte";
    import { PageContainer, AlertDialog, TickingNow } from "@runwisp/ui";
    import { runHealthLine, type RunHealth } from "../../utils/run-health.js";
    import EntityDetailHeader from "../EntityDetailHeader.svelte";
    import PageTabs from "../PageTabs.svelte";
    import type { HeaderMetaItem } from "../EntityDetailHeader.svelte";
    import RunnerOverview from "./RunnerOverview.svelte";
    import RunnerSettings from "./RunnerSettings.svelte";
    import RunnerVariables from "./RunnerVariables.svelte";
    import RunHistory from "../tasks/RunHistory.svelte";
    import type { TaskRun, RunQuery, RunBulkOp, SecretPatch } from "../tasks/types.js";

    import {
        Activity,
        Bell,
        History,
        Zap,
        Pause,
        Play,
        Plus,
        RotateCw,
        RotateCcwClock,
    } from "@lucide/svelte";
    import StatusDotIcon from "./StatusDotIcon.svelte";
    import type {
        Runner,
        RunnerConnection,
        RunnerLiveConnection,
        RunnerSystemStats,
        RunnerTask,
        RunnerToken,
        RunnerTaskCounts,
    } from "./types.js";
    import { createRunnerEditSnapshot, pickRunnerEditFields } from "./runner-detail-state.js";
    import type { RunnerEditFields } from "./runner-detail-state.js";
    import { isDraftPayload } from "../../utils/detail-state.js";
    import { DetailPageState } from "../crud/detail-state.svelte.js";
    import { isLive, onlineDaemonCount, runnerStatus, RUNNER_TONE_TEXT } from "./presence.js";

    type RunnerForm = ReturnType<typeof pickRunnerEditFields>;

    let {
        runner,
        activeConnections = [],
        liveConnections = [],
        activeTasks = [],
        taskPages,
        taskCounts,
        activeTokens = [],
        systemStats = null,
        daemonStats = [],
        runs = [],
        runPages,
        runsLoading = false,
        runsInitialQuery,
        onRunsQueryChange,
        onRunsBulk,
        runsBulkOps,
        onRunClick,
        onSave,
        onSaveEnv,
        secretsBlockedReason,
        onToggle,
        initialTab,
        onTabChange,
        notifications,
        changes,
        onDelete,
        onRestartAgent,
        onCreateToken,
        onRevokeToken,
        onRunTask,
        onOpenTask,
        onNewTask,
        stationUrl,
        health = null,
    } = $props<{
        runner: Runner;
        activeConnections?: RunnerConnection[];
        liveConnections?: RunnerLiveConnection[];
        /** The page of the runner's tasks on screen. */
        activeTasks?: RunnerTask[];
        taskPages: CursorPages;
        taskCounts?: RunnerTaskCounts;
        activeTokens?: RunnerToken[];
        systemStats?: RunnerSystemStats | null;
        daemonStats?: RunnerSystemStats[];
        runs?: TaskRun[];
        runPages: CursorPages;
        runsLoading?: boolean;
        runsInitialQuery?: RunQuery;
        onRunsQueryChange?: (query: RunQuery) => void;
        onRunsBulk?: (op: RunBulkOp, ids: string[]) => Promise<void>;
        runsBulkOps?: RunBulkOp[];
        onRunClick?: (run: TaskRun) => void;
        /** Write actions; omit for read-only members to hide their controls. */
        onSave?: (updatedRunner: Runner) => Promise<void>;
        /** Saves the runner's variables; omit to show them read-only. */
        onSaveEnv?: (env: Record<string, string>, secrets: SecretPatch) => Promise<void>;
        /** Why runs won't get the runner's secrets (an old daemon); shown under its variables. */
        secretsBlockedReason?: string;
        /** Enable or disable the runner; reports its own toasts. */
        onToggle?: (enabled: boolean) => Promise<void>;
        /** Tab to open first ("overview", "runs"), e.g. from ?tab=. */
        initialTab?: string;
        onTabChange?: (tabId: string) => void;
        /** The Notifications tab's content; no tab without it. */
        notifications?: Snippet;
        /** The Changes tab's content (who changed the runner lately); no tab without it. */
        changes?: Snippet;
        /** Reports its own failure toast. */
        onDelete?: (id: string) => Promise<void>;
        onRestartAgent?: () => Promise<void> | void;
        onCreateToken?: (expiresInDays: number) => Promise<string>;
        onRevokeToken?: (hash: string) => Promise<void>;
        onRunTask?: (task: RunnerTask) => void | Promise<void>;
        onOpenTask?: (task: RunnerTask) => void;
        /** Opens New task on this runner. */
        onNewTask?: () => void;
        stationUrl?: string;
        /** How the runner's runs went lately, a line under the header. */
        health?: RunHealth | null;
    }>();

    // Ticks the health line's "Last success" age.
    const clock = new TickingNow(1000);
    $effect(() => clock.start());

    const pageState = new DetailPageState<Runner, RunnerForm, "config">({
        entityKey: "runner",
        draftKeyPrefix: "runwisp:runner-detail-draft",
        pickFormFields: pickRunnerEditFields,
        createSnapshot: createRunnerEditSnapshot,
        isDraftPayload: isDraftPayload<RunnerEditFields>,
        sectionSnapshots: {
            config: createRunnerEditSnapshot,
        },
    });

    // Settings is one field, so it sits on Overview instead of a tab of its own.
    const TAB_IDS = [
        "overview",
        "runs",
        ...(untrack(() => notifications) ? ["notifications"] : []),
        ...(untrack(() => changes) ? ["changes"] : []),
    ];
    // Seeded once; later tab changes come from the user, not the URL.
    const firstTab = untrack(() => initialTab);
    let activeEditTab = $state(firstTab && TAB_IDS.includes(firstTab) ? firstTab : "overview");
    let restartModalOpen = $state(false);

    function handleRestartAgent() {
        restartModalOpen = true;
    }

    const currentRunner = $derived({ ...runner, ...pageState.form });
    // Live-socket freshness, not just a durable audit row, so an uncleanly
    // dropped connection reads as offline and the header agrees with the node
    // table's per-connection liveness.
    const onlineCount = $derived(onlineDaemonCount(liveConnections));
    const connected = $derived(onlineCount > 0);

    // A daemon says at connect whether it would honour a restart (it needs a
    // service manager to bring it back), so offer only what can happen and
    // say why not up front, instead of a restart that is silently refused.
    const online = $derived(
        liveConnections.filter((c: RunnerLiveConnection) => isLive(c.lastHeartbeat)),
    );
    const restartable = $derived(
        online.filter((c: RunnerLiveConnection) => c.restart?.available !== false),
    );
    const restartRefusal = $derived(
        online.find((c: RunnerLiveConnection) => c.restart?.available === false)?.restart?.reason,
    );
    const skippedRestarts = $derived(online.length - restartable.length);

    // The single most important fact: is this runner reachable right now, and
    // through how many daemons. A disabled runner overrides it.
    // Dot + text, as in the runners list and the Overview.
    const statusMeta = $derived.by((): HeaderMetaItem => {
        const st = runnerStatus(!!currentRunner.enabled, onlineCount > 0, currentRunner.lastSeenAt);
        return {
            icon: StatusDotIcon,
            color: `font-medium ${RUNNER_TONE_TEXT[st.tone]}`,
            label: onlineCount > 1 ? `${st.label} · ${onlineCount} daemons` : st.label,
        };
    });

    const healthText = $derived(runHealthLine(health, clock.now));
    const headerMeta = $derived<HeaderMetaItem[]>([
        statusMeta,
        ...(healthText ? [{ label: healthText, icon: Activity }] : []),
    ]);

    // Enable/Disable applies immediately and independently of the staged
    // config form, so an unsaved concurrency edit isn't written along with it.
    let toggling = $state(false);
    async function toggleRunnerEnabled() {
        toggling = true;
        try {
            await onToggle?.(!runner.enabled);
        } finally {
            toggling = false;
        }
    }

    function handleWindowKeydown(event: KeyboardEvent) {
        pageState.handleWindowKeydown(event, handleSave);
    }

    $effect(() => {
        pageState.loadEntity(runner, runner.id);
    });

    $effect(() => {
        pageState.$effect_persistDraft();
    });

    onMount(() => pageState.attachNavigationProtection());

    async function handleSave() {
        if (!onSave) return;
        // A failure throws through to pageState, which toasts it once.
        await pageState.handleSave(async () => {
            await onSave?.(currentRunner);
            return { success: true };
        });
    }
</script>

<svelte:window onkeydown={handleWindowKeydown} />

<PageContainer class="space-y-5">
    <EntityDetailHeader
        title={currentRunner.id}
        breadcrumbItems={[{ label: "Runners", href: "/runners" }, { label: currentRunner.id }]}
        meta={headerMeta}
        secondaryAction={onNewTask && { label: "New task", icon: Plus, onClick: onNewTask }}
        dropdownActions={[
            ...(onToggle
                ? [
                      {
                          label: runner.enabled ? "Disable runner" : "Enable runner",
                          icon: runner.enabled ? Pause : Play,
                          onClick: toggleRunnerEnabled,
                          disabled: toggling,
                      },
                  ]
                : []),
            ...(onRestartAgent
                ? [
                      {
                          label: "Restart daemons",
                          icon: RotateCw,
                          onClick: handleRestartAgent,
                          disabled: restartable.length === 0,
                          // TODO(disabledReason): move this title to the Dropdown's disabledReason.
                          title: !connected
                              ? "No daemon is connected."
                              : restartable.length === 0
                                ? `Can't restart from Station: ${restartRefusal ?? "the daemons can't restart themselves"}.`
                                : undefined,
                      },
                  ]
                : []),
        ]}
        deleteAction={onDelete && {
            label: "Delete runner",
            modalTitle: "Delete runner?",
            modalDescription: `Delete runner "${currentRunner.id}"? This also permanently deletes ${taskCounts?.total === 1 ? "its task" : `its ${taskCounts?.total ?? 0} tasks`}, their schedules and runs. To pause the runner instead, disable it.`,
            onDelete: () => onDelete?.(currentRunner.id),
        }}
    />

    <PageTabs
        tabs={[
            { id: "overview", label: "Overview", icon: Zap },
            { id: "runs", label: "Runs", icon: RotateCcwClock },
            ...(notifications ? [{ id: "notifications", label: "Notifications", icon: Bell }] : []),
            ...(changes ? [{ id: "changes", label: "Changes", icon: History }] : []),
        ]}
        bind:activeTab={activeEditTab}
        onChange={onTabChange}
        class="w-full"
    >
        {#snippet children(tabId)}
            <div>
                {#if tabId === "overview"}
                    <!-- The saved runner: capacity shouldn't move while the limit is typed. -->
                    <RunnerOverview
                        {runner}
                        connections={activeConnections}
                        {liveConnections}
                        {systemStats}
                        {daemonStats}
                        tasks={activeTasks}
                        {taskPages}
                        {taskCounts}
                        tokens={activeTokens}
                        {onCreateToken}
                        {onRevokeToken}
                        {onRunTask}
                        {onOpenTask}
                        {stationUrl}
                    >
                        {#snippet settings()}
                            <RunnerSettings
                                bind:concurrencyLimit={pageState.form.concurrencyLimit}
                                onSave={onSave ? handleSave : undefined}
                                isSaving={pageState.isSaving}
                                dirty={pageState.getSectionDirty("config")}
                            />
                        {/snippet}
                    </RunnerOverview>
                    <div class="mt-6">
                        <RunnerVariables
                            env={runner.env}
                            secrets={runner.secrets}
                            onSave={onSaveEnv}
                            blockedReason={secretsBlockedReason}
                        />
                    </div>
                {:else if tabId === "notifications"}
                    {@render notifications?.()}
                {:else if tabId === "changes"}
                    {@render changes?.()}
                {:else if tabId === "runs"}
                    <RunHistory
                        {runs}
                        pages={runPages}
                        loading={runsLoading}
                        initialQuery={runsInitialQuery}
                        onQueryChange={onRunsQueryChange}
                        onRowClick={onRunClick}
                        onBulk={onRunsBulk}
                        bulkOps={runsBulkOps}
                        showTask
                    />
                {/if}
            </div>
        {/snippet}
    </PageTabs>
</PageContainer>

<AlertDialog
    bind:open={restartModalOpen}
    title="Restart daemons?"
    description={`This asks every daemon connected as runner "${currentRunner.id}" to restart. Runs in progress on them may be interrupted.${
        skippedRestarts > 0
            ? ` ${skippedRestarts} of them can't restart from Station and ${skippedRestarts === 1 ? "is" : "are"} skipped: ${restartRefusal ?? "no service manager to bring it back"}.`
            : ""
    }`}
    confirmLabel="Restart daemons"
    cancelLabel="Cancel"
    onConfirm={async () => {
        await onRestartAgent?.();
    }}
/>

<AlertDialog
    bind:open={pageState.leaveGuardModalOpen}
    title="Leave with unsaved changes?"
    description="You have unsaved runner edits. If you leave now, those changes will be lost."
    confirmLabel="Leave without saving"
    cancelLabel="Stay"
    confirmVariant="danger"
    onConfirm={() => pageState.confirmLeaveNavigation()}
    onCancel={() => pageState.cancelLeaveNavigation()}
/>
