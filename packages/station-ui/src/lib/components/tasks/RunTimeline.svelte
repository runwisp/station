<!--
  Renders the per-run lifecycle events from
  GET .../runs/{runId}/events as a vertical timeline. The backend
  returns rows oldest-first as { id, ts, kind, detail } where `detail` is a
  compact-JSON string (possibly empty, possibly not JSON); we render it
  subtly and parse it defensively.
-->
<script lang="ts">
    import {
        Inbox,
        Clock,
        Hourglass,
        Send,
        CheckCheck,
        Play,
        TriangleAlert,
        RefreshCw,
        Hand,
        Skull,
        TimerOff,
        SkipForward,
        Flag,
        Circle,
        History,
    } from "@lucide/svelte";
    import type { Component } from "svelte";
    import {
        formatClockTime,
        formatDuration,
        formatFullDateTime,
    } from "@runwisp/ui/utils/format.js";
    import { getEndReasonText, getStatusDisplay, TRIGGER_DISPLAY } from "./status-display.js";
    import type { RunEvent, RunTrigger } from "./types.js";

    interface Props {
        events: RunEvent[];
        loading?: boolean;
    }

    let { events, loading = false }: Props = $props();

    interface KindDisplay {
        label: string;
        icon: Component;
        tone: "neutral" | "info" | "success" | "warning" | "danger";
    }

    // Keyed off the backend's execution_events.kind values
    // (apps/backend/internal/services/scheduler timeline writers): enqueued,
    // deferred-offline, deferred-queue, dispatched, daemon-acked, running,
    // protocol-error, redispatched, stop-requested, reaped, timed-out,
    // skipped, terminal, corrected, resumed.
    const KIND_DISPLAY: Record<string, KindDisplay> = {
        enqueued: { label: "Queued", icon: Inbox, tone: "neutral" },
        "deferred-offline": { label: "Waiting for the runner", icon: Clock, tone: "warning" },
        "deferred-queue": { label: "Waiting for a free slot", icon: Hourglass, tone: "warning" },
        dispatched: { label: "Sent to runner", icon: Send, tone: "info" },
        "daemon-acked": { label: "Runner confirmed", icon: CheckCheck, tone: "info" },
        running: { label: "Started", icon: Play, tone: "info" },
        "protocol-error": {
            label: "Runner reported a problem",
            icon: TriangleAlert,
            tone: "danger",
        },
        redispatched: { label: "Sent again", icon: RefreshCw, tone: "warning" },
        "stop-requested": { label: "Stop requested", icon: Hand, tone: "warning" },
        reaped: { label: "Gave up", icon: Skull, tone: "danger" },
        "timed-out": { label: "Time limit passed", icon: TimerOff, tone: "danger" },
        skipped: { label: "Skipped", icon: SkipForward, tone: "neutral" },
        terminal: { label: "Ended", icon: Flag, tone: "neutral" },
        // The runner reconnected and reported how a run marked
        // crashed/connection-lost really ended; the row now shows that.
        corrected: { label: "Runner reported the real result", icon: History, tone: "info" },
        // The runner reconnected still running a run marked
        // crashed/connection-lost; the row reads running again.
        resumed: { label: "Runner reconnected, still running", icon: History, tone: "info" },
    };

    // Lifecycle order, for ties and for clocks that disagree (the runner's
    // ack can carry a timestamp a hair before the station's enqueue).
    const STAGE: Record<string, number> = {
        enqueued: 0,
        dispatched: 1,
        "daemon-acked": 2,
        running: 3,
        terminal: 9,
    };
    // A stage sorts no earlier than the first event of any stage before it:
    // "running" carries the runner's clock, "dispatched" the station's, and a
    // runner a little behind would otherwise put Started before Sent.
    const ordered = $derived.by(() => {
        const ms = (e: RunEvent) => new Date(e.ts).getTime();
        const first = new Map<number, number>();
        for (const e of events) {
            const s = STAGE[e.kind];
            if (s != null) first.set(s, Math.min(first.get(s) ?? Infinity, ms(e)));
        }
        const key = (e: RunEvent) => {
            if (e.kind === "enqueued") return -Infinity;
            const s = STAGE[e.kind];
            if (s == null) return ms(e);
            let k = ms(e);
            for (const [stage, t] of first) if (stage < s) k = Math.max(k, t);
            return k;
        };
        return [...events].sort(
            (a, b) => key(a) - key(b) || (STAGE[a.kind] ?? 5) - (STAGE[b.kind] ?? 5),
        );
    });

    function displayFor(kind: string): KindDisplay {
        return (
            KIND_DISPLAY[kind] ?? {
                label: kind.replace(/[-_]/g, " ").replace(/^\w/, (c) => c.toUpperCase()),
                icon: Circle,
                tone: "neutral",
            }
        );
    }

    const TONE_DOT: Record<KindDisplay["tone"], string> = {
        neutral: "bg-outline-hover text-on-surface-muted",
        info: "text-info-soft-text bevel-info-soft-text",
        success: "text-success-soft-text bevel-success-soft-text",
        warning: "text-warning-soft-text bevel-warning-soft-text",
        danger: "text-danger-soft-text bevel-danger-soft-text",
    };

    // `detail` is a compact-JSON object from the backend timeline writers
    // (apps/backend/internal/services/scheduler: domain.EventDetail calls).
    // Say what it means instead of dumping its keys; internal ids
    // (connectionId, fanOutOf, retryOf) stay out. Never throw on bad input.
    function parseDetail(detail: string | null | undefined): Record<string, string> | string {
        const raw = detail?.trim();
        if (!raw) return {};
        try {
            const parsed: unknown = JSON.parse(raw);
            if (parsed && typeof parsed === "object") {
                return Object.fromEntries(
                    Object.entries(parsed as Record<string, unknown>).map(([k, v]) => [
                        k,
                        typeof v === "object" ? JSON.stringify(v) : String(v),
                    ]),
                );
            }
            return String(parsed);
        } catch {
            return raw;
        }
    }

    // The ended step takes its run's outcome tone.
    function toneFor(kind: string, detail: string | null | undefined): KindDisplay["tone"] {
        const d = displayFor(kind);
        if (kind !== "terminal") return d.tone;
        const parsed = parseDetail(detail);
        const status = typeof parsed === "string" ? "" : parsed.status;
        const variant = getStatusDisplay(status).statusVariant;
        return status === "ok" ? "success" : variant === "failed" ? "danger" : "neutral";
    }

    // Time since the previous step, the part worth reading in a lifecycle.
    function gap(i: number): string | null {
        if (i === 0) return null;
        const ms = new Date(ordered[i].ts).getTime() - new Date(ordered[i - 1].ts).getTime();
        return ms >= 1000 ? `+${formatDuration(ms)}` : null;
    }

    const neverStarted = $derived(!events.some((e) => e.kind === "running"));

    function describe(kind: string, detail: string | null | undefined): string {
        const d = parseDetail(detail);
        if (typeof d === "string") return d;
        const parts: string[] = [];
        const outcome = (status?: string, reason?: string) =>
            [
                status ? getStatusDisplay(status).label : "",
                getEndReasonText(reason, null, neverStarted),
            ]
                .filter(Boolean)
                .join(": ");
        switch (kind) {
            case "enqueued": {
                const trigger = TRIGGER_DISPLAY[d.triggeredBy as RunTrigger]?.label;
                if (d.retryOf) parts.push("Retry of a failed run");
                else if (d.triggeredByRun)
                    parts.push(`Triggered by another run (${trigger ?? "chain"})`);
                else if (trigger) parts.push(trigger === "Manual" ? "Started by hand" : trigger);
                break;
            }
            case "dispatched":
                if (d.fanOutOf) parts.push("Fan-out copy");
                if (Number(d.attempt) > 1) parts.push(`Attempt ${d.attempt}`);
                break;
            case "redispatched":
                if (d.ackAttempt) parts.push(`Attempt ${d.ackAttempt}`);
                break;
            case "corrected":
                parts.push(
                    `Was ${outcome(d.fromStatus, d.fromEndReason) || "unknown"}, now ${outcome(d.status, d.endReason) || "unknown"}`,
                );
                if (d.exitCode) parts.push(`exit ${d.exitCode}`);
                break;
            case "terminal":
            case "skipped":
            case "timed-out":
            case "reaped":
                parts.push(outcome(kind === "terminal" ? d.status : undefined, d.endReason));
                if (d.detail) parts.push(d.detail);
                if (d.reason) parts.push(d.reason);
                break;
            default:
                if (d.reason) parts.push(d.reason);
                if (d.message) parts.push(d.code ? `${d.code}: ${d.message}` : d.message);
                if (d.detail) parts.push(d.detail);
        }
        return parts.filter(Boolean).join(" · ");
    }
</script>

{#if loading}
    <div class="text-on-surface-faint py-6 text-center text-sm">Loading timeline…</div>
{:else if events.length === 0}
    <div class="text-on-surface-faint py-6 text-center text-sm">
        Nothing has happened to this run yet.
    </div>
{:else}
    <ol class="relative ml-1">
        {#each ordered as event, i (event.id)}
            {@const d = displayFor(event.kind)}
            {@const detailText = describe(event.kind, event.detail)}
            {@const after = gap(i)}
            <li class="relative flex gap-3 pb-5 last:pb-0">
                {#if i < ordered.length - 1}
                    <span
                        class="bg-outline-faint absolute top-7 left-[13px] h-[calc(100%-1.25rem)] w-px"
                        aria-hidden="true"
                    ></span>
                {/if}
                <span
                    class="z-10 flex h-7 w-7 shrink-0 items-center justify-center rounded-full {TONE_DOT[
                        toneFor(event.kind, event.detail)
                    ]}"
                >
                    <d.icon size={14} />
                </span>
                <div class="min-w-0 flex-1 pt-0.5">
                    <div class="flex flex-wrap items-baseline justify-between gap-x-3">
                        <span class="text-on-surface text-sm font-medium">{d.label}</span>
                        <span
                            class="text-on-surface-faint font-mono text-xs tabular-nums"
                            title={formatFullDateTime(new Date(event.ts))}
                        >
                            {#if after}<span class="text-on-surface-muted mr-2">{after}</span>{/if}
                            {formatClockTime(new Date(event.ts))}
                        </span>
                    </div>
                    {#if detailText}
                        <p class="text-on-surface-muted mt-0.5 text-xs break-words">
                            {detailText}
                        </p>
                    {/if}
                </div>
            </li>
        {/each}
    </ol>
{/if}
