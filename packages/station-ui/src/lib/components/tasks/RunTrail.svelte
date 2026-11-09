<!--
  Where the run sits: its breadcrumb (starting from the list it was opened
  from) goes to the top bar, and the run's neighbours in the task show here
  as a stepper ([ and ] step to them).
-->
<script lang="ts">
    import { ChevronLeft, ChevronRight } from "@lucide/svelte";
    import { isTypingTarget } from "@runwisp/ui/utils/typing-target.js";
    import { runNumber, taskRef } from "@runwisp/station-common";
    import { publishTrail } from "../../page-trail.svelte.js";
    import type { TaskRun } from "./types.js";

    interface Props {
        run: TaskRun;
        taskName: string;
        tasksHref: string;
        taskHref?: string;
        from: "runs" | "runner" | null;
        prev: TaskRun | null;
        next: TaskRun | null;
        runHref?: (runId: string) => string;
    }

    let { run, taskName, tasksHref, taskHref, from, prev, next, runHref }: Props = $props();

    publishTrail(() => [
        ...(from === "runs"
            ? [{ label: "Runs", href: "/runs" }]
            : from === "runner"
              ? [
                    { label: "Runners", href: "/runners" },
                    { label: run.runnerId, href: `/runners/${run.runnerId}` },
                ]
              : [{ label: "Tasks & Services", href: tasksHref }]),
        {
            label: from === "runner" ? taskName : taskRef(run.runnerId, taskName),
            ...(taskHref ? { href: taskHref } : {}),
        },
        { label: `Run ${runNumber(run)}` },
    ]);

    let prevLink: HTMLAnchorElement | undefined = $state();
    let nextLink: HTMLAnchorElement | undefined = $state();
    function onkeydown(e: KeyboardEvent) {
        if (e.defaultPrevented || e.altKey || e.ctrlKey || e.metaKey || isTypingTarget(e.target))
            return;
        // Click the link so the app's router takes it, as a pointer would.
        const link = e.key === "[" ? prevLink : e.key === "]" ? nextLink : null;
        if (link) {
            e.preventDefault();
            link.click();
        }
    }

    const navClass =
        "text-on-surface-muted hover:bg-surface-sunken hover:text-on-surface flex items-center gap-0.5 rounded-[3px] px-1.5 py-1 font-mono text-xs tabular-nums";
</script>

<svelte:window {onkeydown} />

{#if runHref && (prev || next)}
    <nav class="flex items-center" aria-label="Other runs of this task">
        {#if prev}
            <a
                bind:this={prevLink}
                class={navClass}
                href={runHref(prev.id)}
                title="Previous run {runNumber(prev)} ([)"
                ><ChevronLeft size={14} />{runNumber(prev)}</a
            >
        {/if}
        {#if next}
            <a
                bind:this={nextLink}
                class={navClass}
                href={runHref(next.id)}
                title="Next run {runNumber(next)} (])"
                >{runNumber(next)}<ChevronRight size={14} /></a
            >
        {/if}
    </nav>
{/if}
