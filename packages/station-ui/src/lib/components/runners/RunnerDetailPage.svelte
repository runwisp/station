<script lang="ts">
    import type { CursorPages } from "../../utils/cursor-pages.svelte.js";
    import { onMount, untrack } from "svelte";
    import { Tabs, PageContainer, Card, AlertDialog } from "@runwisp/ui";
    import EntityDetailHeader from "../EntityDetailHeader.svelte";
    import type { HeaderMetaItem } from "../EntityDetailHeader.svelte";
    import RunnerOverview from "./RunnerOverview.svelte";
    import RunnerSettings from "./RunnerSettings.svelte";
    import RunHistory from "../tasks/RunHistory.svelte";
    import type { TaskRun, RunQuery } from "../tasks/types.js";

    import { Zap, Server, Pause, Play, RotateCw, RotateCcwClock } from "@lucide/svelte";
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
        onRunClick,
        onSave,
        onToggle,
        initialTab,
        onTabChange,
        onDelete,
        onRestartAgent,
        onCreateToken,
        onRevokeToken,
        onRunTask,
        onOpenTask,
        stationUrl,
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
        onRunClick?: (run: TaskRun) => void;
        /** Write actions; omit for read-only members to hide their controls. */
        onSave?: (updatedRunner: Runner) => Promise<void>;
        /** Enable or disable the runner; reports its own toasts. */
        onToggle?: (enabled: boolean) => Promise<void>;
        /** Tab to open first ("overview", "runs"), e.g. from ?tab=. */
        initialTab?: string;
        onTabChange?: (tabId: string) => void;
        /** Reports its own failure toast. */
        onDelete?: (id: string) => Promise<void>;
        onRestartAgent?: () => Promise<void> | void;
        onCreateToken?: (expiresInDays: number) => Promise<string>;
        onRevokeToken?: (hash: string) => Promise<void>;
        onRunTask?: (task: RunnerTask) => void | Promise<void>;
        onOpenTask?: (task: RunnerTask) => void;
        stationUrl?: string;
    }>();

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
    const TAB_IDS = ["overview", "runs"];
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

    const headerMeta = $derived<HeaderMetaItem[]>([statusMeta]);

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

