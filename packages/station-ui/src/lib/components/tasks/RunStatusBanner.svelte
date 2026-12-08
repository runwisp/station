<!--
  The strip under the run line: the log line that most likely explains the
  outcome (the why itself sits under the headline), trouble with the log
  itself, and how this run sits among the task's others. Hidden when there
  is nothing to add.
-->
<script lang="ts">
    import { RefreshCw, ArrowRight, WifiOff } from "@lucide/svelte";
    import { isTerminalExecStatus } from "@runwisp/station-common";
    import type { RunStory } from "./run-story.js";
    import type { TaskRun } from "./types.js";
    import type { StreamStatusState } from "./stream-state.js";

    interface Props {
        run: TaskRun;
        story: RunStory;
        /** Last state reported by the log stream's status frames. */
        streamState?: StreamStatusState | null;
        streamDetail?: string | null;
        /** The log couldn't be loaded, or the live stream gave up. */
        streamFailed?: boolean;
        streamFailedReason?: string | null;
        /** Result of the most recent Stop action. */
        stopOutcome?: "stopping" | "noop" | null;
        onRetryStream?: () => void;
        /** The run's last stderr line (else last output line), quoted on failure. */
        lastLine?: string | null;
        /** "3rd failure in a row" and the like. */
        streak?: string | null;
        /** A newer run that settles what this one means. */
        newer?: { label: string; href: string } | null;
    }

    let {
        run,
        story,
        streamState = null,
        streamDetail = null,
        streamFailed = false,
        streamFailedReason = null,
        stopOutcome = null,
        onRetryStream,
        lastLine = null,
        streak = null,
        newer = null,
    }: Props = $props();

    const terminal = $derived(isTerminalExecStatus(run.status));
    // The why sits under the headline (RunLine); the strip quotes the log
    // line that backs it, when the log is too long to show it already.
    const quote = $derived(story.body === "console" && story.quote ? lastLine : null);

    // Trouble with the log rather than the run.
    const logTrouble = $derived.by((): string | null => {
        if (streamFailed)
            return terminal
                ? (streamFailedReason ?? "The log couldn't be loaded.")
                : `Live output stopped. ${streamFailedReason ?? "Lost the connection to the log stream."}`;
        if (terminal) return null;
        if (streamState === "replay-timeout")
            return streamDetail || "The runner didn't send the earlier output in time.";
        if (streamState === "replay-error")
            return `The runner couldn't replay the earlier output${streamDetail ? `: ${streamDetail}` : "."}`;
        return null;
    });

    const stopNote = $derived(stopOutcome === "noop" ? "It had already finished." : null);

    const shown = $derived(!!(quote || logTrouble || stopNote || streak || newer));
</script>

{#if shown}
    <div
        class="border-outline-faint flex flex-wrap items-center gap-x-3 gap-y-1 border-b px-4 py-2 text-xs md:px-6"
    >
        {#if quote}
            <code
                class="text-on-surface-muted line-clamp-2 min-w-0 flex-1 basis-60 font-mono text-[12px] leading-5 break-words"
                title={quote}>{quote}</code
            >
        {/if}
        {#if logTrouble}
            <span class="text-warning-soft-text inline-flex items-center gap-1.5">
                <WifiOff size={13} class="shrink-0" aria-hidden="true" />
                {logTrouble}
            </span>
            {#if onRetryStream}
                <button
                    type="button"
                    class="text-primary inline-flex shrink-0 cursor-pointer items-center gap-1.5 font-medium hover:underline"
                    onclick={onRetryStream}
                >
                    <RefreshCw size={13} />
                    Reload logs
                </button>
            {/if}
        {/if}
        {#if stopNote}
            <span class="text-on-surface-muted">{stopNote}</span>
        {/if}
        {#if streak || newer}
            <span class="text-on-surface-muted ml-auto inline-flex shrink-0 items-center gap-3">
                {#if streak}<span>{streak}</span>{/if}
                {#if newer}
                    <span
                        >Since then <a
                            class="text-primary inline-flex items-center gap-1 font-medium hover:underline"
                            href={newer.href}>{newer.label} <ArrowRight size={13} /></a
                        ></span
                    >
                {/if}
            </span>
        {/if}
    </div>
{/if}
