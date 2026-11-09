<!-- A service's instances, above its runs: a crash-loop banner when one is
     crashing, then one two-line row per instance linking to the run it is
     on. Not a table: there is usually one instance, and most of its columns
     would read 0 or a dash. The overall state and the controls live in the
     page header. -->
<script lang="ts">
    import { TickingNow, formatDuration } from "@runwisp/ui";
    import {
        formatClockTime,
        formatDayMonth,
        formatFullDateTime,
    } from "@runwisp/ui/utils/format.js";
    import { ArrowRight, TriangleAlert } from "@lucide/svelte";
    import { slide } from "svelte/transition";
    import { serviceCrashLoop } from "./status-display.js";
    import type { ServiceStatus, ServiceInstanceState } from "./types.js";

    interface Props {
        /** Latest supervisor snapshot, or null when none is on hand. */
        status?: ServiceStatus | null;
        /** False when the runner is offline or the service never reported. */
        available?: boolean;
        /** The runner is offline: the page already says so, so stay quiet. */
        runnerOffline?: boolean;
        /** An operator action is in flight: its restarts aren't a crash. */
        busy?: boolean;
        /** The page of an instance's run, which tails its output. */
        runHref?: (runId: string) => string;
    }

    let {
        status = null,
        available = false,
        runnerOffline = false,
        busy = false,
        runHref,
    }: Props = $props();

    // Ticks the uptimes without a refetch.
    const clock = new TickingNow(1000);
    $effect(() => clock.start());

    type ServiceInstance = NonNullable<ServiceStatus>["instances"][number];

    const instanceStyles: Record<ServiceInstanceState, { dot: string; text: string }> = {
        running: { dot: "bg-success", text: "text-success" },
        restarting: { dot: "bg-warning animate-pulse", text: "text-warning" },
        stopped: { dot: "bg-on-surface-faint", text: "text-on-surface-muted" },
        fatal: { dot: "bg-danger", text: "text-danger" },
    };

    // Only an up (or partly up) service can be crash looping; a stopped one
    // says Stopped, and an operator action in flight isn't a crash.
    const crashing = $derived(
        status && !busy && (status.state === "running" || status.state === "degraded")
            ? serviceCrashLoop(status)
            : null,
    );

    // The quiet line under an instance: only what it has to say.
    function instanceFacts(inst: ServiceInstance): { text: string; tone?: string }[] {
        const up =
            inst.startedAt && inst.state === "running"
                ? clock.now.getTime() - inst.startedAt.getTime()
                : null;
        return [
            // Whole seconds: a fresh instance reads 0s, not a ticking "282ms".
            up != null && { text: `Up ${up < 1000 ? "0s" : formatDuration(up)}` },
            up != null &&
                inst.startedAt && {
                    text: `since ${formatDayMonth(inst.startedAt)} ${formatClockTime(inst.startedAt)}`,
                },
            inst.daemon && { text: inst.daemon },
            inst.pid && { text: `PID ${inst.pid}` },
            inst.restartCount > 0 && {
                text: `${inst.restartCount} ${inst.restartCount === 1 ? "restart" : "restarts"}`,
                tone: inst.startFails ? "text-warning-soft-text" : undefined,
            },
            inst.lastExitCode != null && { text: `last exit ${inst.lastExitCode}` },
        ].filter((f): f is { text: string; tone?: string } => !!f);
    }
    // The crash banner's instance, by index; with several daemons the first
    // one of that index (they all crash alike, or the banner says which).
    const crashingRunId = $derived(
        crashing ? status?.instances.find((i) => i.index === crashing.instance)?.runId : undefined,
    );
</script>

{#if available && status}
    <section class="space-y-3">
        {#if crashing}
            <div
                transition:slide={{ duration: 200 }}
                class="border-warning-soft-border bg-warning-soft flex items-start gap-3 rounded-md border px-4 py-3"
            >
                <TriangleAlert size={20} class="text-warning-soft-text mt-0.5 shrink-0" />
                <div class="min-w-0">
                    <div class="text-warning-soft-text text-sm font-semibold">
                        {crashing.exit === 0 ? "Exits too soon" : "Crashing"}: restarted {crashing.restarts}
                        {crashing.restarts === 1 ? "time" : "times"}{crashing.exit != null
                            ? `, last exit ${crashing.exit}`
                            : ""}
                    </div>
                    <div class="text-on-surface-muted mt-0.5 text-xs">
                        {#if crashing.exitText}{crashing.exitText}.{" "}{/if}
                        {#if runHref && crashingRunId}
                            <a class="text-primary hover:underline" href={runHref(crashingRunId)}
                                >Open its last run</a
                            >
                        {/if}
                    </div>
                </div>
            </div>
        {/if}

