<!--
  Fills the page body of a run that has no log: one still waiting to start
  (laid over the console, which stays mounted to take the first line), or one
  that ended without ever starting. It says what happened or what the run is
  waiting for, and offers the one next step.
-->
<script lang="ts">
    import { RotateCcw, Server, ListTree } from "@lucide/svelte";
    import { Button, LinkButton } from "@runwisp/ui";
    import type { RunStory } from "./run-story.js";

    interface Props {
        story: RunStory;
        runnerId: string;
        /** The run's runner page, offered while the run waits for it. */
        runnerHref?: string;
        onCancel?: () => void;
        onRerun?: () => void;
        rerunning?: boolean;
        /** Why Rerun can't start a run right now (task disabled, trashed). */
        rerunBlocked?: string | null;
        onTimeline?: () => void;
        /** A quiet line under the reason ("3rd failure in a row"). */
        note?: string | null;
    }

    let {
        story,
        runnerId,
        runnerHref,
        onCancel,
        onRerun,
        rerunning = false,
        rerunBlocked = null,
        onTimeline,
        note = null,
    }: Props = $props();

    const TONE: Record<RunStory["tone"], string> = {
        calm: "text-success",
        info: "text-primary",
        muted: "text-on-surface-faint",
        warn: "text-warning",
        danger: "text-danger",
    };
    const Icon = $derived(story.icon);
    const offline = $derived(story.body === "waiting" && story.tone === "warn");
</script>

{#snippet rerunIcon()}<RotateCcw size={14} />{/snippet}
{#snippet runnerIcon()}<Server size={14} />{/snippet}
{#snippet timelineIcon()}<ListTree size={14} />{/snippet}

<div
    class="bg-surface flex h-full min-h-[20rem] flex-1 items-center justify-center px-6 py-12"
    role="status"
>
    <div class="flex max-w-md flex-col items-center text-center">
        {#if story.body === "never-ran"}
            <!-- The header above already names the outcome; this says why. -->
            <p class="text-on-surface text-base text-pretty">
                {story.why ?? "This run never started."}
            </p>
        {:else}
            <span
                class="bg-surface-raised border-outline-faint mb-5 flex size-12 items-center justify-center rounded-full border {TONE[
                    story.tone
                ]}"
            >
                <Icon
                    size={22}
                    class={story.busy ? "animate-spin [animation-duration:2.5s]" : ""}
                />
            </span>
            <h2 class="text-on-surface text-lg font-semibold text-balance">
                {story.panelTitle ?? story.headline}
            </h2>
            {#if story.why}
                <p class="text-on-surface-muted mt-1.5 text-sm text-pretty">{story.why}</p>
            {/if}
        {/if}
        {#if note}
            <p class="text-on-surface-faint mt-1 text-xs">{note}</p>
        {/if}

        <div class="mt-6 flex flex-wrap items-center justify-center gap-2">
            {#if story.body === "never-ran" && onRerun && story.rerun}
                <Button
                    size="sm"
                    icon={rerunIcon}
                    loading={rerunning}
                    disabled={!!rerunBlocked}
                    title={rerunBlocked ?? undefined}
                    onclick={onRerun}>Rerun</Button
                >
            {/if}
            {#if offline && runnerHref}
                <LinkButton size="sm" variant="secondary" href={runnerHref} icon={runnerIcon}
                    >Open runner {runnerId}</LinkButton
                >
            {/if}
            {#if story.body === "waiting" && story.stop && onCancel}
                <Button size="sm" variant="ghost" onclick={onCancel}>{story.stop.label} run</Button>
            {/if}
            {#if story.body === "never-ran" && onTimeline}
                <Button size="sm" variant="ghost" icon={timelineIcon} onclick={onTimeline}
                    >See timeline</Button
                >
            {/if}
        </div>
        {#if story.body === "never-ran" && rerunBlocked}
            <p class="text-on-surface-faint mt-3 text-xs">{rerunBlocked}</p>
        {/if}
    </div>
</div>
