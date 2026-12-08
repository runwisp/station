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
    import InfoTip from "../InfoTip.svelte";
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
            inst.lastSignal && { text: `last killed by ${inst.lastSignal}` },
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
            {@const n = crashing.restarts}
            <div
                transition:slide={{ duration: 200 }}
                class="bevel-warning-soft-text flex flex-wrap items-center gap-x-3 gap-y-1 rounded-[3px] px-4 py-2.5"
            >
                <TriangleAlert size={16} class="text-warning-soft-text shrink-0" />
                <span class="text-warning-soft-text text-sm font-semibold"
                    >{crashing.exit === 0 ? "Exits too soon" : "Crashing"}</span
                >
                <span class="text-on-surface-muted font-mono text-xs tabular-nums"
                    >{crashing.streak
                        ? `${n} failed ${n === 1 ? "start" : "starts"} in a row`
                        : `restarted ${n}×`}{crashing.exit != null
                        ? ` · exit ${crashing.exit}`
                        : ""}</span
                >
                <InfoTip
                    text={[
                        crashing.exitText && `${crashing.exitText}.`,
                        crashing.exit === 0
                            ? "It exits before healthy_after, which counts as a failed start: a service must stay in the foreground."
                            : "It stops before healthy_after, which counts as a failed start.",
                        "The runner keeps restarting it until restart_attempts failed starts in a row.",
                    ]
                        .filter(Boolean)
                        .join(" ")}
                />
                {#if runHref && crashingRunId}
                    <a
                        href={runHref(crashingRunId)}
                        class="text-on-surface-muted hover:text-on-surface hover:bevel-neutral -mr-1.5 ml-auto flex items-center gap-1 rounded-[3px] px-1.5 py-0.5 font-mono text-xs"
                        >Last run <ArrowRight size={12} /></a
                    >
                {/if}
            </div>
        {/if}

        <div>
            <h3
                data-rw-heading
                class="text-on-surface-faint mb-2 font-mono text-[11px] font-medium tracking-[0.14em] uppercase"
                title="Reported {formatFullDateTime(status.reportedAt)}"
            >
                Instances
            </h3>
            <div
                class="bg-surface-raised shadow-card divide-outline-faint divide-y overflow-hidden rounded-[3px]"
            >
                <!-- Keyed by position: two daemons can share a label (same
                     host or NAT address), and a duplicate key crashes the page. -->
                {#each status.instances as inst, n (n)}
                    {@const style = instanceStyles[inst.state]}
                    {@const href = inst.runId && runHref ? runHref(inst.runId) : undefined}
                    {@const facts = instanceFacts(inst)}
                    <svelte:element
                        this={href ? "a" : "div"}
                        {href}
                        class={[
                            "flex items-center gap-3 px-5 py-3",
                            href && "hover:bevel-neutral group",
                        ]}
                    >
                        <span class={["h-2.5 w-2.5 shrink-0 rounded-full", style.dot]}></span>
                        <div class="min-w-0 flex-1">
                            <p class="text-sm">
                                <span class="text-on-surface font-medium"
                                    >Instance {inst.index + 1}</span
                                >
                                <span class="text-on-surface-faint" aria-hidden="true">·</span>
                                <span class={["capitalize", style.text]}>{inst.state}</span>
                            </p>
                            {#if facts.length}
                                <p
                                    class="text-on-surface-muted mt-0.5 truncate text-xs tabular-nums"
                                >
                                    {#each facts as fact, i (i)}
                                        {#if i > 0}<span
                                                class="text-on-surface-faint mx-1"
                                                aria-hidden="true">·</span
                                            >{/if}
                                        <span class={fact.tone}>{fact.text}</span>
                                    {/each}
                                </p>
                            {/if}
                        </div>
                        {#if href}
                            <span
                                class="text-primary inline-flex shrink-0 items-center gap-1 text-sm font-medium whitespace-nowrap group-hover:underline"
                            >
                                {inst.state === "running" ? "Live output" : "Last run"}
                                <ArrowRight size={14} />
                            </span>
                        {/if}
                    </svelte:element>
                {:else}
                    <div class="text-on-surface-faint px-6 py-6 text-center text-sm">
                        No instances running.
                    </div>
                {/each}
            </div>
        </div>
    </section>
{:else if !runnerOffline}
    <p class="text-on-surface-faint text-sm">
        No status from the runner yet. Its instances show here once the service reports.
    </p>
{/if}
