<!--
  Runner overview. One connected daemon reads as a machine: connectivity with
  its token beside live CPU/RAM vitals. Several daemons sharing the token read
  as a pool: the daemon list beside capacity (slots matter there). Offline, the
  reconnect panel sits beside capacity. The capacity limit is edited inside the
  vitals or capacity panel; all share the Task activity table below.
-->

<script lang="ts">
    import type { Snippet } from "svelte";
    import type { CursorPages } from "../../utils/cursor-pages.svelte.js";
    import { Card, Progress, Separator } from "@runwisp/ui";
    import RunnerConnectivity from "./RunnerConnectivity.svelte";
    import RunnerHostVitals from "./RunnerHostVitals.svelte";
    import RunnerDaemons from "./RunnerDaemons.svelte";
    import RunnerTaskActivity from "./RunnerTaskActivity.svelte";
    import RunnerTokenList from "./RunnerTokenList.svelte";
    import { isLive, onlineDaemonCount } from "./presence.js";
    import type {
        Runner,
        RunnerConnection,
        RunnerLiveConnection,
        RunnerSystemStats,
        RunnerTask,
        RunnerToken,
        RunnerTaskCounts,
    } from "./types.js";

    interface Props {
        runner: Runner;
        connections?: RunnerConnection[];
        liveConnections?: RunnerLiveConnection[];
        systemStats?: RunnerSystemStats | null;
        /** Per-daemon snapshots, for the daemon cards of a pooled runner. */
        daemonStats?: RunnerSystemStats[];
        tasks?: RunnerTask[];
        taskPages: CursorPages;
        taskCounts?: RunnerTaskCounts;
        tokens?: RunnerToken[];
        onCreateToken?: (expiresInDays: number) => Promise<string>;
        onRevokeToken?: (hash: string) => Promise<void>;
        onRunTask?: (task: RunnerTask) => void | Promise<void>;
        onOpenTask?: (task: RunnerTask) => void;
        stationUrl?: string;
        /** The capacity-limit editor, rendered inside the vitals or capacity panel. */
        settings?: Snippet;
    }

    let {
        runner,
        connections = [],
        liveConnections = [],
        systemStats = null,
        daemonStats = [],
        tasks = [],
        taskPages,
        taskCounts,
        tokens = [],
        onCreateToken,
        onRevokeToken,
        onRunTask,
        onOpenTask,
        stationUrl,
        settings,
    }: Props = $props();

    // "Connected" tracks a fresh live socket, not just a durable audit row, so a
    // daemon that died without a clean disconnect correctly reads as offline (and
    // this agrees with the per-daemon liveness in RunnerDaemons).
    const online = $derived(onlineDaemonCount(liveConnections));
    const connected = $derived(online > 0);
    const pooled = $derived(online > 1);

    // Real "in flight" work: active runs claimed by this runner's live
    // connections (the backend's per-connection count on the durable rows).
    const liveIds = $derived(
        new Set(liveConnections.filter((c) => isLive(c.lastHeartbeat)).map((c) => c.connectionId)),
    );
    const runningNow = $derived(
        connections
            .filter((c) => liveIds.has(c.id))
            .reduce((sum, c) => sum + (c.activeRuns ?? 0), 0),
    );
    // Services aren't runs: the ones with an instance up count separately.
    const runningServices = $derived(taskCounts?.runningServices ?? 0);

    // Newest live-heartbeat timestamp, for the host connectivity panel. Passed
    // as epoch ms so the panel can render it as a live-ticking "Xs ago".
    const heartbeatAt = $derived.by(() => {
        const times = liveConnections
            .map((c) => new Date(c.lastHeartbeat).getTime())
            .filter((t) => Number.isFinite(t));
        return times.length ? Math.max(...times) : undefined;
    });

    const failingCount = $derived(taskCounts?.failing ?? 0);
    const disabledCount = $derived(taskCounts?.disabled ?? 0);
</script>

<!-- The limit is edited where it shows: beside the in-flight count it caps. -->
{#snippet capacityCard()}
    <Card padding="none" class="flex h-full flex-col">
        <div class="px-5 pt-5">
            <h3 class="text-on-surface text-sm font-semibold">Capacity</h3>
        </div>
        <div class="flex flex-col gap-5 px-5 pt-4 pb-5">
            <div>
                <div
                    class="text-on-surface-faint font-mono text-[11px] font-medium tracking-[0.14em] uppercase"
                >
                    In flight / total slots
                </div>
                <div class="text-on-surface mt-0.5 text-xl font-semibold">
                    {runningNow}
                    <span class="text-on-surface-faint text-sm font-normal"
                        >/ {runner.concurrencyLimit ?? "∞"}</span
                    >
                </div>
                {#if runner.concurrencyLimit}
                    <Progress value={runningNow} max={runner.concurrencyLimit} class="mt-2" />
                {/if}
            </div>
            <!-- -mb-2 trims the column's gap-5 so the rule sits 12px above the grid. -->
            <Separator class="-mb-2" />
            <div class="grid grid-cols-2 gap-3">
                <div>
                    <div
                        class="text-on-surface-faint font-mono text-[11px] font-medium tracking-[0.14em] uppercase"
                    >
                        Tasks
                    </div>
                    <div class="text-on-surface mt-0.5 text-lg font-semibold">
                        {taskCounts?.total ?? 0}
                    </div>
                    {#if failingCount > 0}
                        <div class="text-danger-soft-text text-xs">
                            {failingCount} failing
                        </div>
                    {/if}
                </div>
                <div>
                    <div
                        class="text-on-surface-faint font-mono text-[11px] font-medium tracking-[0.14em] uppercase"
                    >
                        Disabled
                    </div>
                    <div class="text-on-surface mt-0.5 text-lg font-semibold">
                        {disabledCount}
                    </div>
                </div>
            </div>
            {#if settings}
                <Separator class="-mb-2" />
                {@render settings()}
            {/if}
        </div>
    </Card>
{/snippet}

<div class="space-y-6">
    {#if pooled}
        <div class="grid grid-cols-1 gap-6 lg:grid-cols-[1.6fr_1fr]">
            <RunnerDaemons
                {connections}
                {liveConnections}
                {daemonStats}
                {onCreateToken}
                {stationUrl}
            />

            {@render capacityCard()}
        </div>

        <!-- Tokens authorize every daemon of the runner, so they live beside the
             daemon list. -->
        {#if onCreateToken && onRevokeToken}
            <div class="flex justify-end">
                <RunnerTokenList {tokens} onCreate={onCreateToken} onRevoke={onRevokeToken} />
            </div>
        {/if}
    {:else if connected}
        <div class="grid grid-cols-1 gap-6 lg:grid-cols-[1.5fr_1fr]">
            <RunnerConnectivity
                connected
                connection={connections[0]}
                stats={systemStats}
                {heartbeatAt}
                {tokens}
                {onCreateToken}
                {onRevokeToken}
                {stationUrl}
            />
            {#if systemStats}
                <RunnerHostVitals
                    stats={systemStats}
                    {runningNow}
                    {runningServices}
                    {heartbeatAt}
                    {settings}
                />
            {:else}
                {@render capacityCard()}
            {/if}
        </div>
    {:else}
        <div class="grid grid-cols-1 gap-6 lg:grid-cols-[1.5fr_1fr]">
            <RunnerConnectivity
                connected={false}
                lastSeenAt={runner.lastSeenAt ?? null}
                {tokens}
                {onCreateToken}
                {onRevokeToken}
                {stationUrl}
            />
            {@render capacityCard()}
        </div>
    {/if}

    <RunnerTaskActivity
        {tasks}
        pages={taskPages}
        showDistribution={pooled}
        offline={!connected && !!runner.lastSeenAt}
        {onRunTask}
        {onOpenTask}
    />
</div>
