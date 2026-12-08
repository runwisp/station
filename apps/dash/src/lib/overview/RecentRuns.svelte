<script lang="ts">
    import { ArrowRight, ChevronRight } from "@lucide/svelte";
    import { goto } from "$app/navigation";
    import { SvelteSet } from "svelte/reactivity";
    import { Button, StatusDot } from "@runwisp/ui";
    import type { StatusDotTone } from "@runwisp/ui";
    import { formatDuration } from "@runwisp/ui/utils/format.js";
    import { TaskRef, TRIGGER_DISPLAY } from "@runwisp/station-ui";

    import type { RunRow } from "#lib/api/overview.js";
    import { foldRuns } from "./fold.js";

    let {
        runs,
        loading,
        canCreate,
        now,
        relShort,
    }: {
        /** Newest first, running services already left out. */
        runs: RunRow[];
        loading: boolean;
        /** Offer New task in the empty state. */
        canCreate: boolean;
        /** The page clock, so running durations tick. */
        now: number;
        relShort: (date: Date) => string;
    } = $props();

    const folds = $derived(foldRuns(runs));
    // Keyed by the fold's newest run: a new run starts a new fold, which
    // starts collapsed.
    const open = new SvelteSet<string>();
    function toggle(id: string) {
        if (open.has(id)) open.delete(id);
        else open.add(id);
    }

    function statusTone(status: RunRow["status"]): StatusDotTone {
        switch (status) {
            case "success":
                return "success";
            case "failed":
                return "danger";
            case "running":
                return "primary";
            case "paused":
                return "warning";
            default:
                return "muted";
        }
    }

    const trigger = (row: RunRow) => TRIGGER_DISPLAY[row.trigger as keyof typeof TRIGGER_DISPLAY];
</script>

<!-- What ran, then how it went; the times stack on the right where the eye
     lands last. The dot already says it succeeded, so the status is only
     spelled out when it didn't. -->
{#snippet runRow(row: RunRow, nested = false)}
    {@const t = trigger(row)}
    <a
        href={`/tasks/${row.taskId}/runs/${row.id}`}
        class={[
            "flex items-center gap-3 py-2.5 pr-4 hover:bevel-neutral",
            nested ? "bg-surface-sunken/30 pl-10" : "pl-4",
        ]}
    >
        <StatusDot size="md" tone={statusTone(row.status)} pulse={row.status === "running"} />
        <div class="min-w-0 flex-1">
            <p class="flex min-w-0 gap-1.5 text-sm font-medium text-on-surface">
                <!-- Nested under its fold, which already names the task. -->
                {#if !nested}<TaskRef runnerId={row.runnerId} name={row.name} />{/if}
                <span
                    class={[
                        "shrink-0 tabular-nums",
                        nested ? "text-on-surface" : "font-normal text-on-surface-faint",
                    ]}>{row.number}</span
                >
            </p>
            <p class="flex min-w-0 items-center gap-1.5 text-xs text-on-surface-muted">
                {#if row.status !== "success"}
                    <span class={row.status === "failed" ? "font-medium text-danger-soft-text" : ""}
                        >{row.statusLabel}</span
                    >
                    <span class="text-on-surface-faint" aria-hidden="true">·</span>
                {/if}
                {#if t}<t.icon size={12} class="shrink-0" />{/if}
                <span class="truncate">{t?.label ?? row.trigger}</span>
            </p>
        </div>
        <div class="shrink-0 text-right tabular-nums">
            <p class="text-sm text-on-surface">
                {#if row.status === "running"}
                    {formatDuration(now - row.startedAt.getTime())}
                {:else if row.durationMs > 0}
                    {formatDuration(row.durationMs)}
                {:else}
                    <span class="text-on-surface-faint">—</span>
                {/if}
            </p>
            <p class="text-xs text-on-surface-faint" title={row.startedAt.toLocaleString()}>
                {relShort(row.startedAt)}
            </p>
        </div>
    </a>
{/snippet}

<!-- A streak of successes of one task, as one row that opens in place. -->
{#snippet foldRow(head: RunRow, rest: RunRow[])}
    {@const t = trigger(head)}
    {@const expanded = open.has(head.id)}
    <button
        type="button"
        onclick={() => toggle(head.id)}
        aria-expanded={expanded}
        class="flex w-full items-center gap-3 px-4 py-2.5 text-left hover:bevel-neutral"
    >
        <StatusDot size="md" tone="success" />
        <div class="min-w-0 flex-1">
            <p class="flex min-w-0 items-center gap-1.5 text-sm font-medium text-on-surface">
                <TaskRef runnerId={head.runnerId} name={head.name} />
                <span class="shrink-0 font-normal text-on-surface-faint tabular-nums"
                    >{head.number}</span
                >
                <ChevronRight
                    size={14}
                    class="shrink-0 text-on-surface-faint transition-transform {expanded
                        ? 'rotate-90'
                        : ''}"
                />
            </p>
            <p class="flex min-w-0 items-center gap-1.5 text-xs text-on-surface-muted">
                {#if t}<t.icon size={12} class="shrink-0" />{/if}
                <span class="truncate">{t?.label ?? head.trigger}</span>
                <span class="text-on-surface-faint" aria-hidden="true">·</span>
                <span class="truncate">all succeeded</span>
            </p>
        </div>
        <div class="shrink-0 text-right tabular-nums">
            <p class="font-mono text-sm text-on-surface">×{rest.length + 1}</p>
            <p class="text-xs text-on-surface-faint" title={head.startedAt.toLocaleString()}>
                {relShort(head.startedAt)}
            </p>
        </div>
    </button>
{/snippet}

<div class={["lift relative flex flex-col rounded-[3px]", runs.length > 0 && "lg:flex-1"]}>
    <section
        class="flex flex-1 flex-col overflow-hidden rounded-[3px] bg-surface-raised shadow-card"
    >
        <div class="flex items-center gap-2 border-b border-outline-faint px-4 py-3">
            <h2 class="flex-1 text-sm text-on-surface">Recent runs</h2>
            <a
                href="/runs"
                class="flex items-center gap-1 text-xs text-on-surface-muted hover:text-primary"
            >
                View all <ArrowRight size={12} />
            </a>
        </div>
        {#if loading && runs.length === 0}
            <p class="px-4 py-10 text-center text-sm text-on-surface-faint">Loading runs…</p>
        {:else if runs.length === 0}
            <div class="space-y-3 px-4 py-10 text-center">
                <p class="text-sm text-on-surface-faint">No runs yet. Run a task to see it here.</p>
                {#if canCreate}
                    <Button variant="secondary" size="sm" onclick={() => goto("/tasks/new")}>
                        New task
                    </Button>
                {/if}
            </div>
        {:else}
            <!-- Wide: absolute, so the list adds no height and the card takes the
             right column's. Rows that don't fit wrap into a second column,
             clipped off the right edge, so none is cut in half. The min height
             keeps 10 rows when the right column is short. -->
            <div class="relative flex-1 lg:min-h-[35rem]">
                <div
                    class="divide-y divide-outline-faint lg:absolute lg:inset-0 lg:flex lg:flex-col lg:flex-wrap lg:overflow-hidden lg:[&>*]:w-full max-lg:[&>*:nth-child(n+11)]:hidden"
                >
                    {#each folds as { head, rest } (head.id)}
                        {#if rest.length === 0}
                            {@render runRow(head)}
                        {:else}
                            {@render foldRow(head, rest)}
                            {#if open.has(head.id)}
                                {#each [head, ...rest] as row (row.id)}
                                    {@render runRow(row, true)}
                                {/each}
                            {/if}
                        {/if}
                    {/each}
                    <!-- Last in the wrap, so it only shows when every row fits:
                     says why the list ends there. -->
                    <p class="px-4 py-3 text-xs text-on-surface-faint">
                        That's the last {runs.length}
                        {runs.length === 1 ? "run" : "runs"}.
                        <a href="/runs" class="text-on-surface-muted hover:text-primary">View all</a
                        >
                    </p>
                </div>
            </div>
        {/if}
    </section>
</div>
