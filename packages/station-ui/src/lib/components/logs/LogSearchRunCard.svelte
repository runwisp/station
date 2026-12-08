<!--
  One run's matches in OrgLogSearch: the run, its source badges, and its
  matching lines with their context on the console surface, the first
  FOLDED of them until asked for the rest. Every line links to the run's log
  at that line (the run page's ?line=).
-->
<script lang="ts">
    import { Badge, Link, formatRelativeTime } from "@runwisp/ui";
    import { ansiLineToHtml } from "@runwisp/ui/log-console/ansi.js";
    import { formatRunTime, runNumber } from "@runwisp/station-common";
    import TaskRef from "../tasks/TaskRef.svelte";
    import { lineBlocks, markedHtml } from "./search-view.js";
    import type { LogSearchLine, LogSearchRun } from "./types.js";

    let { run, pattern }: { run: LogSearchRun; pattern: RegExp | null } = $props();

    const FOLDED = 5;
    let unfolded = $state(false);
    const shown = $derived(unfolded ? run.hits : run.hits.slice(0, FOLDED));
    const runHref = $derived(`/tasks/${run.taskId}/runs/${run.runId}`);
    // The run's start; a run from an older station has only its first hit's time.
    const ts = $derived(run.startedAt ?? run.hits[0].line.ts);

    const MARK =
        "rounded-[2px] bg-[color-mix(in_srgb,var(--rw-term-warn)_40%,transparent)] text-inherit";

    const STREAM_TEXT: Record<string, string> = {
        stderr: "text-[var(--rw-ansi-red)]",
        system: "text-[var(--rw-con-dim)]",
    };

    // Terms are marked on the matching line only, not its context.
    function lineHtml(line: LogSearchLine, hit: boolean): string {
        const html = ansiLineToHtml(line.text);
        return hit ? markedHtml(html, pattern, MARK) : html;
    }
</script>

<li class="bg-surface-raised shadow-card overflow-hidden rounded-[3px]">
    <div class="border-outline-faint bg-surface-sunken flex items-center gap-3 border-b px-3 py-2">
        <TaskRef
            runnerId={run.runnerId}
            name={run.taskName}
            class="text-on-surface min-w-0 text-sm font-medium"
        />
        <Link href={runHref} variant="muted" class="shrink-0 font-mono text-xs">
            {runNumber({ id: run.runId, taskCounter: run.taskCounter })}
        </Link>
        <span class="ml-auto flex shrink-0 items-center gap-2">
            {#if ts}
                <span class="text-on-surface-muted text-xs" title={formatRunTime(ts)}>
                    {formatRelativeTime(ts)}
                </span>
            {/if}
            <!-- Stored is the norm; a run found only in its runner's own logs says so. -->
            {#if run.sources.includes("runner") && !run.sources.includes("index")}
                <Badge size="sm">On runner</Badge>
            {/if}
            {#if run.hits.length > 1}
                <span class="text-on-surface-muted text-xs">{run.hits.length} matches</span>
            {/if}
        </span>
    </div>
    <div class="bg-[var(--rw-con-bg)] py-1 font-mono text-xs leading-5 text-[var(--rw-con-text)]">
        {#each lineBlocks(shown) as block, i (block[0].n)}
            {#if i > 0}
                <div class="w-14 text-right text-[var(--rw-con-gutter)] select-none">⋯</div>
            {/if}
            {#each block as line (line.n)}
                <a
                    href="{runHref}?line={line.n}"
                    class="flex gap-3 pr-3 hover:bg-[color-mix(in_srgb,var(--rw-con-text)_6%,transparent)] {line.hit
                        ? 'bg-[color-mix(in_srgb,var(--rw-term-warn)_8%,transparent)]'
                        : ''}"
                    title="Open the run's log at line {line.n + 1}"
                >
                    <span
                        class="w-14 shrink-0 text-right select-none {line.hit
                            ? 'text-[var(--rw-con-dim)]'
                            : 'text-[var(--rw-con-gutter)]'}">{line.n + 1}</span
                    >
                    <!-- ansiLineToHtml escapes the text and markedHtml only moves it between text nodes. -->
                    <!-- eslint-disable-next-line svelte/no-at-html-tags -->
                    <span
                        class="min-w-0 wrap-anywhere whitespace-pre-wrap {STREAM_TEXT[
                            line.stream
                        ] ?? ''}"
                        >{@html lineHtml(line, line.hit)}{#if line.truncated}<span
                                class="text-[var(--rw-con-dim)]"
                                title="Line cut off at 4 KiB; open the run's log for all of it"
                                >…</span
                            >{/if}</span
                    >
                </a>
            {/each}
        {/each}
        {#if run.hits.length > shown.length}
            <button
                type="button"
                onclick={() => (unfolded = true)}
                class="w-full py-1 pl-[4.75rem] text-left text-[var(--rw-con-dim)] hover:text-[var(--rw-con-text)]"
            >
                Show {run.hits.length - shown.length} more {run.hits.length - shown.length === 1
                    ? "match"
                    : "matches"}
            </button>
        {/if}
    </div>
</li>
