<script lang="ts">
    import { Server, Clock, Plus, Activity } from "@lucide/svelte";
    import { Card, Badge, Button, Separator } from "@runwisp/ui";
    import ConnectDaemonModal from "./ConnectDaemonModal.svelte";
    import type {
        RunnerConnection,
        RunnerLiveConnection,
        RunnerCapabilities,
        RunnerSystemStats,
    } from "./types.js";
    import { formatRelativeCompact, TickingNow } from "@runwisp/ui";
    import { formatAgentVersion, presenceFor, liveHeartbeatMap } from "./presence.js";

    const CAPABILITY_LABELS: { key: keyof RunnerCapabilities; label: string }[] = [
        { key: "shell", label: "Shell" },
        { key: "container", label: "Container" },
        { key: "compose", label: "Compose" },
        { key: "http", label: "HTTP" },
        { key: "config", label: "Config" },
    ];

    interface Props {
        connections: RunnerConnection[];
        /**
         * Live registry connections (from /connections/live). Their
         * lastHeartbeat drives the per-connection freshness label. Matched to
         * the durable connection cards by id === connectionId.
         */
        liveConnections?: RunnerLiveConnection[];
        /** Per-daemon heartbeat snapshots, matched to cards by connection id. */
        daemonStats?: RunnerSystemStats[];
        onCreateToken?: (expiresInDays: number) => Promise<string>;
        stationUrl?: string;
    }

    let {
        connections,
        liveConnections = [],
        daemonStats = [],
        onCreateToken,
        stationUrl,
    }: Props = $props();
    // Ticks "Connected for" and "Last seen" without a refetch.
    const clock = new TickingNow(1000);
    $effect(() => clock.start());
    let isConnectOpen = $state(false);

    // connectionId -> lastHeartbeat, so each durable card can show whether the
    // socket is still live and how fresh its last heartbeat is (shared presence
    // logic so the header, host panel, and this table read liveness identically).
    const liveByConnId = $derived(liveHeartbeatMap(liveConnections));
    const statsByConnId = $derived(new Map(daemonStats.map((s) => [s.connectionId, s])));
</script>

<div class="space-y-4">
    <div class="flex flex-col justify-between gap-4 sm:flex-row sm:items-center">
        <div>
            <h3 class="text-on-surface text-base font-semibold">Daemons</h3>
            <p class="text-on-surface-muted text-sm">
                Every daemon connected with this runner's token. Runs go to one of them, or to each
                of them when a task fans out.
            </p>
        </div>
        <div class="flex shrink-0 items-center gap-2">
            {#if onCreateToken}
                <Button variant="primary" size="sm" onclick={() => (isConnectOpen = true)}>
                    {#snippet icon()}<Plus size={14} />{/snippet}
                    Connect a daemon
                </Button>
            {/if}
        </div>
    </div>

    {#if connections.length === 0}
        <div
            class="border-outline bg-surface/50 rounded-[3px] border border-dashed py-12 text-center"
        >
            <Server size={32} class="text-on-surface-faint mx-auto mb-3" />
            <h4 class="text-on-surface text-sm font-medium">No daemon connected</h4>
            <p class="text-on-surface-muted mt-1 text-xs">
                {#if onCreateToken}
                    Generate a token and run the daemon on your machine.
                {:else}
                    This runner is currently offline.
                {/if}
            </p>
            {#if onCreateToken}
                <Button
                    variant="primary"
                    size="sm"
                    class="mt-5"
                    onclick={() => (isConnectOpen = true)}
                >
                    {#snippet icon()}<Plus size={14} />{/snippet}
                    Connect a daemon
                </Button>
            {/if}
        </div>
    {:else}
        <div class="grid grid-cols-1 gap-4 md:grid-cols-2 lg:grid-cols-3">
            {#each connections as conn (conn.id)}
                {@const live = presenceFor(conn.id, liveByConnId, clock.now)}
                {@const stats = statsByConnId.get(conn.id)}
                <Card class="group hover:border-outline-hover relative">
                    <div class="flex h-full flex-col">
                        <div class="mb-4 flex items-center gap-3">
                            <div
                                class="flex h-10 w-10 items-center justify-center rounded-[3px] {live.online
                                    ? 'text-success-soft-text bevel-success-soft-text'
                                    : 'bevel-neutral text-on-surface-faint'}"
                            >
                                <Server size={20} />
                            </div>
                            <div>
                                <div class="text-on-surface font-mono text-sm font-medium">
                                    {stats?.instanceName || stats?.host || "Unknown host"}
                                </div>
                                <div
                                    class="flex items-center gap-1.5 text-xs font-medium {live.online
                                        ? 'text-success'
                                        : 'text-on-surface-muted'}"
                                >
                                    <div
                                        class="h-1.5 w-1.5 rounded-full {live.online
                                            ? 'bg-success animate-pulse'
                                            : 'bg-on-surface-faint'}"
                                    ></div>
                                    {live.label}
                                    <!-- The address the station saw: a NAT or proxy. -->
                                    {#if conn.ip}
                                        <span class="text-on-surface-faint font-normal"
                                            >· connected from {conn.ip}</span
                                        >
                                    {/if}
                                </div>
                            </div>
                        </div>

                        <Separator class="mt-auto mb-4" />
                        <div class="grid grid-cols-2 gap-x-2 gap-y-4">
                            <div>
                                <div
                                    class="text-on-surface-faint mb-1 font-mono text-[11px] font-medium tracking-[0.14em] uppercase"
                                >
                                    Daemon
                                </div>
                                <Badge variant="default" size="sm" class="font-mono"
                                    >v{formatAgentVersion(conn.agentVersion)}</Badge
                                >
                            </div>
                            <div>
                                <div
                                    class="text-on-surface-faint mb-1 font-mono text-[11px] font-medium tracking-[0.14em] uppercase"
                                >
                                    Connected for
                                </div>
                                <div class="text-on-surface-muted flex items-center gap-1 text-xs">
                                    <Clock size={12} />
                                    {formatRelativeCompact(conn.connectedAt, clock.now)}
                                </div>
                            </div>
                            {#if stats}
                                <div>
                                    <div
                                        class="text-on-surface-faint mb-1 font-mono text-[11px] font-medium tracking-[0.14em] uppercase"
                                    >
                                        CPU
                                    </div>
                                    <div
                                        class="text-on-surface-muted text-xs"
                                        title="{stats.cpuCores} cores"
                                    >
                                        {Math.round(stats.cpuUsage)}%
                                    </div>
                                </div>
                                <div>
                                    <div
                                        class="text-on-surface-faint mb-1 font-mono text-[11px] font-medium tracking-[0.14em] uppercase"
                                    >
                                        Memory
                                    </div>
                                    <div class="text-on-surface-muted text-xs">
                                        {Math.round(stats.memUsage)}%
                                    </div>
                                </div>
                            {/if}
                            <div class="col-span-2">
                                <div
                                    class="text-on-surface-faint mb-1 font-mono text-[11px] font-medium tracking-[0.14em] uppercase"
                                >
                                    Running now
                                </div>
                                <div class="text-on-surface-muted flex items-center gap-1 text-xs">
                                    <Activity size={12} class="text-primary" />
                                    {conn.activeRuns ?? 0} run{(conn.activeRuns ?? 0) === 1
                                        ? ""
                                        : "s"}
                                </div>
                            </div>
                            <div class="col-span-2">
                                <div
                                    class="text-on-surface-faint mb-1 font-mono text-[11px] font-medium tracking-[0.14em] uppercase"
                                >
                                    Fingerprint
                                </div>
                                <div
                                    class="bg-surface text-on-surface-muted truncate rounded-[3px] px-1.5 py-1 font-mono text-xs"
                                    title={conn.fingerprint}
                                >
                                    {conn.fingerprint || "No fingerprint"}
                                </div>
                            </div>
                            {#if conn.capabilities}
                                <div class="col-span-2">
                                    <div
                                        class="text-on-surface-faint mb-1 font-mono text-[11px] font-medium tracking-[0.14em] uppercase"
                                    >
                                        Capabilities
                                    </div>
                                    <div class="flex flex-wrap gap-1">
                                        {#each CAPABILITY_LABELS as { key, label } (key)}
                                            {@const cap = conn.capabilities[key]}
                                            {#if cap}
                                                <span
                                                    class="inline-flex items-center gap-1 rounded-[3px] px-1.5 py-0.5 text-[10px] font-medium {cap.available
                                                        ? 'bevel-success-soft-text text-success-soft-text'
                                                        : 'bevel-neutral text-on-surface-faint'}"
                                                    title={cap.available
                                                        ? `${label} available`
                                                        : (cap.reason ?? `${label} unavailable`)}
                                                >
                                                    <span
                                                        class="h-1.5 w-1.5 rounded-full {cap.available
                                                            ? 'bg-success'
                                                            : 'bg-outline-hover'}"
                                                    ></span>
                                                    {label}
                                                </span>
                                            {/if}
                                        {/each}
                                    </div>
                                </div>
                            {/if}
                        </div>
                    </div>
                </Card>
            {/each}
        </div>
    {/if}
</div>

{#if onCreateToken}
    <ConnectDaemonModal bind:open={isConnectOpen} {onCreateToken} {stationUrl} />
{/if}
