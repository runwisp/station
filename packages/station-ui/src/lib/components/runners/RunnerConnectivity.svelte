<!--
  Connectivity & access for a single-host runner. A host is a machine (a pet):
  the connection and the token that authorizes it are ONE lifecycle, so they
  live together here rather than in separate tabs. When the host is connected
  this shows its identity + runner tokens + a connect command; when it's
  disconnected the panel flips to a reconnect hero: the page's job changes
  from "monitor" to "get it back online". A runner that never connected gets
  a neutral "waiting for first connection" instead.
-->

<script lang="ts">
    import { Server, WifiOff, SquareTerminal } from "@lucide/svelte";
    import { Card, Button, Link, TickingNow } from "@runwisp/ui";
    import RunnerTokenList from "./RunnerTokenList.svelte";
    import ConnectDaemonModal from "./ConnectDaemonModal.svelte";
    import { formatRelativeCompact, formatTimeHM } from "@runwisp/ui";
    import { formatAgentVersion } from "./presence.js";
    import type {
        RunnerCloseReason,
        RunnerConnection,
        RunnerSystemStats,
        RunnerToken,
        RunnerCapabilities,
    } from "./types.js";

    interface Props {
        connected: boolean;
        connection?: RunnerConnection;
        stats?: RunnerSystemStats | null;
        /** Epoch ms of the newest live heartbeat; rendered as a live "Xs ago". */
        heartbeatAt?: number;
        /** When a daemon was last connected; null = never connected. */
        lastSeenAt?: Date | string | null;
        /** Why the last connection closed, and when an expired token was last tried. */
        closeReason?: RunnerCloseReason;
        expiredTokenAt?: Date | string;
        tokens: RunnerToken[];
        /** Token management; omit for members without runners.manage.tokens. */
        onCreateToken?: (expiresInDays: number) => Promise<string>;
        onRevokeToken?: (hash: string) => Promise<void>;
        stationUrl?: string;
        /** The runner's queued runs, linked from the offline card when there are any. */
        queued?: number;
        queuedHref?: string;
    }

    let {
        connected,
        connection,
        stats = null,
        heartbeatAt,
        lastSeenAt = null,
        closeReason,
        expiredTokenAt,
        tokens,
        onCreateToken,
        onRevokeToken,
        stationUrl,
        queued = 0,
        queuedHref,
    }: Props = $props();

    let connectOpen = $state(false);

    // A 1s clock so the connectivity relative times ("Connected 3m ago", "Last
    // heartbeat 16s ago") count up live without a manual refresh. Reading
    // clock.now inside a derived subscribes it to the tick.
    const clock = new TickingNow(1000);
    $effect(() => clock.start());
    const connectedLabel = $derived.by(() => {
        void clock.now;
        return connection?.connectedAt
            ? `${formatRelativeCompact(connection.connectedAt)} ago`
            : undefined;
    });
    const lastSeenLabel = $derived.by(() => {
        void clock.now;
        return lastSeenAt ? `${formatRelativeCompact(lastSeenAt)} ago` : undefined;
    });
    // Why it is offline, in one line; null when the station doesn't know.
    // Only a token problem is fixed from here, so only it gets a button.
    const offlineReason = $derived.by((): { text: string; token: boolean } | null => {
        void clock.now;
        if (expiredTokenAt) {
            const ago = formatRelativeCompact(expiredTokenAt);
            return { text: `Token rejected (expired) ${ago} ago`, token: true };
        }
        const at = lastSeenAt ? formatTimeHM(lastSeenAt) : "";
        switch (closeReason) {
            case "stopped":
                return { text: "Daemon stopped cleanly", token: false };
            case "heartbeat-lost":
                return { text: `Heartbeat lost at ${at}`, token: false };
            case "token-expired":
                return { text: `Token expired at ${at}`, token: true };
            case "token-revoked":
                return { text: `Token revoked at ${at}`, token: true };
            case "lost":
                return { text: `Connection lost at ${at}`, token: false };
        }
        return null;
    });
    const heartbeatLabel = $derived.by(() => {
        void clock.now;
        return heartbeatAt != null ? `${formatRelativeCompact(heartbeatAt)} ago` : undefined;
    });

    const CAPS: { key: keyof RunnerCapabilities; label: string }[] = [
        { key: "shell", label: "shell" },
        { key: "container", label: "container" },
        { key: "http", label: "http" },
        { key: "config", label: "config" },
    ];

    const availableCaps = $derived(
        connection?.capabilities
            ? CAPS.filter(({ key }) => connection.capabilities?.[key]?.available).map(
                  (c) => c.label,
              )
            : [],
    );
</script>

<!-- Only when runs are waiting: they can be cancelled from the Runs tab. -->
{#snippet waiting()}
    {#if queued > 0 && queuedHref}
        <Link href={queuedHref} variant="primary" class="mt-2 text-sm"
            >{queued} {queued === 1 ? "run" : "runs"} waiting</Link
        >
    {/if}
{/snippet}

{#if connected}
    <!-- Its own height: stretched to the vitals card it left a blank band. -->
    <Card padding="none" class="flex flex-col self-start">
        <div class="flex items-baseline justify-between gap-3 px-5 pt-5">
            <h3 class="text-on-surface text-sm font-semibold">Connectivity &amp; access</h3>
        </div>
        <div class="flex flex-col gap-4 px-5 pt-4 pb-5">
            <dl class="grid grid-cols-[auto_1fr] gap-x-6 gap-y-2 text-sm">
                <dt class="text-on-surface-faint">Machine</dt>
                <dd
                    class="text-on-surface truncate text-right font-medium"
                    title={stats?.host ?? ""}
                >
                    {stats?.host || "—"}
                </dd>
                <dt class="text-on-surface-faint">Platform</dt>
                <dd class="text-on-surface text-right font-medium">
                    {stats ? `${stats.os} / ${stats.arch}` : "—"}
                </dd>
                <dt class="text-on-surface-faint">Daemon</dt>
                <dd class="text-on-surface text-right font-mono text-xs">
                    v{formatAgentVersion(connection?.agentVersion ?? stats?.version)}
                </dd>
                <!-- The address the station saw: a NAT or proxy, not the machine's own. -->
                <dt class="text-on-surface-faint">Connected from</dt>
                <dd class="text-on-surface text-right font-mono text-xs">
                    {connection?.ip || "—"}
                </dd>
                {#if connectedLabel}
                    <dt class="text-on-surface-faint">Connected</dt>
                    <dd class="text-on-surface text-right font-medium">{connectedLabel}</dd>
                {/if}
                {#if heartbeatLabel}
                    <dt class="text-on-surface-faint">Last heartbeat</dt>
                    <dd class="text-on-surface text-right font-medium">{heartbeatLabel}</dd>
                {/if}
                {#if availableCaps.length}
                    <dt class="text-on-surface-faint">Capabilities</dt>
                    <dd class="text-on-surface text-right font-medium">
                        {availableCaps.join(" · ")}
                    </dd>
                {/if}
            </dl>

            {#if onCreateToken && onRevokeToken}
                <div class="flex flex-wrap items-center gap-2">
                    <RunnerTokenList {tokens} onCreate={onCreateToken} onRevoke={onRevokeToken} />
                    <Button variant="secondary" size="sm" onclick={() => (connectOpen = true)}>
                        {#snippet icon()}<SquareTerminal size={14} />{/snippet}
                        Connect command
                    </Button>
                </div>
            {/if}
        </div>
    </Card>
{:else if !lastSeenAt}
    <!-- Never connected: a setup step still to do, not an outage. -->
    <Card class="h-full">
        <div class="flex flex-col items-center px-4 py-8 text-center">
            <div
                class="bg-surface-sunken text-on-surface-muted mb-4 flex h-12 w-12 items-center justify-center rounded-full"
            >
                <Server size={22} />
            </div>
            <h3 class="text-on-surface text-base font-semibold">Waiting for first connection</h3>
            <p class="text-on-surface-muted mt-1 max-w-md text-sm">
                Run the connect command on the machine. This page updates as soon as the daemon
                connects.
            </p>
            {@render waiting()}
            {#if onCreateToken}
                <Button variant="primary" class="mt-5" onclick={() => (connectOpen = true)}>
                    {#snippet icon()}<SquareTerminal size={16} />{/snippet}
                    Show connect command
                </Button>
            {/if}
        </div>
    </Card>
{:else}
    <div class="h-full space-y-4">
        <Card class="bevel-danger-soft-text h-full border-transparent">
            <div class="flex flex-col items-center px-4 py-8 text-center">
                <div
                    class="bevel-danger-soft-text text-danger-soft-text mb-4 flex h-12 w-12 items-center justify-center rounded-full"
                >
                    <WifiOff size={22} />
                </div>
                <!-- No status pill: the page header already says Offline. -->
                <h3 class="text-on-surface text-base font-semibold">Reconnect this host</h3>
                {#if lastSeenLabel}
                    <p class="text-on-surface-faint mt-0.5 text-xs">Last seen {lastSeenLabel}</p>
                {/if}
                {#if offlineReason}
                    <p class="text-on-surface-muted mt-1 max-w-md text-sm">{offlineReason.text}</p>
                {:else}
                    <p class="text-on-surface-muted mt-1 max-w-md text-sm">
                        The daemon isn't connected. Runs due meanwhile wait for it, one per task by
                        default. Run the connect command on the machine to bring it online.
                    </p>
                {/if}
                {@render waiting()}
                {#if onCreateToken && (!offlineReason || offlineReason.token)}
                    <Button variant="primary" class="mt-5" onclick={() => (connectOpen = true)}>
                        {#snippet icon()}<Server size={16} />{/snippet}
                        {offlineReason ? "Create token" : "Show connect command"}
                    </Button>
                {/if}
            </div>
        </Card>
    </div>
{/if}

{#if onCreateToken}
    <ConnectDaemonModal bind:open={connectOpen} {onCreateToken} {stationUrl} />
{/if}
