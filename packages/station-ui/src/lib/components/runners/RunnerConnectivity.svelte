<!--
  Connectivity & access for a single-host runner. A host is a machine (a pet):
  the connection and the token that authorizes it are ONE lifecycle, so they
  live together here rather than in separate tabs. When the host is connected
  this shows its identity + access tokens + a connect command; when it's
  disconnected the panel flips to a reconnect hero: the page's job changes
  from "monitor" to "get it back online". A runner that never connected gets
  a neutral "waiting for first connection" instead.
-->

<script lang="ts">
    import { Server, Wifi, WifiOff, SquareTerminal } from "@lucide/svelte";
    import { Card, Button, TickingNow } from "@runwisp/ui";
    import RunnerTokenList from "./RunnerTokenList.svelte";
    import ConnectDaemonModal from "./ConnectDaemonModal.svelte";
    import { formatRelativeCompact } from "@runwisp/ui";
    import { formatAgentVersion } from "./presence.js";
    import type {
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
        tokens: RunnerToken[];
        /** Token management; omit for members without runners.manage.tokens. */
        onCreateToken?: (expiresInDays: number) => Promise<string>;
        onRevokeToken?: (hash: string) => Promise<void>;
        stationUrl?: string;
    }

    let {
        connected,
        connection,
        stats = null,
        heartbeatAt,
        lastSeenAt = null,
        tokens,
        onCreateToken,
        onRevokeToken,
        stationUrl,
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

