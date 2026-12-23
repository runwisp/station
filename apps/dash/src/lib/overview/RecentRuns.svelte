<script lang="ts">
    import { ChevronRight } from "@lucide/svelte";
    import { SvelteSet } from "svelte/reactivity";
    import { Card, EmptyState, LinkButton, Spinner, StatusDot } from "@runwisp/ui";
    import type { StatusDotTone } from "@runwisp/ui";
    import { formatAge, formatDateTime, formatDuration } from "@runwisp/ui/utils/format.js";
    import { TaskRef, TRIGGER_DISPLAY } from "@runwisp/station-ui";
    import { formatRunTime } from "@runwisp/station-common";

    import PanelHead from "./PanelHead.svelte";
    import type { RunRow } from "#lib/api/overview.js";
    import { foldRuns } from "./fold.js";

    let {
        runs,
        loading,
        canCreate,
        now,
    }: {
        /** Newest first, running services already left out. */
        runs: RunRow[];
        loading: boolean;
        /** Offer New task in the empty state. */
        canCreate: boolean;
        /** The page clock, so running durations and ages tick. */
        now: Date;
    } = $props();

    const folds = $derived(foldRuns(runs));
    // Enough rows to fill the right column's height; fewer keep their own
    // height rather than leave a tall empty card.
    const fill = $derived(folds.length >= 10);
    // Keyed by the fold's newest run: a new run starts a new fold, which
    // starts collapsed.
    const open = new SvelteSet<string>();
    function toggle(id: string) {
        if (open.has(id)) open.delete(id);
        else open.add(id);
    }

    function statusTone(row: RunRow): StatusDotTone {
        switch (row.status) {
            case "success":
                // A service is meant to stay up: a clean exit isn't good news.
                return row.trigger === "service" ? "muted" : "success";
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
            "flex items-center gap-3 rounded-[3px] py-2 pr-2.5 hover:bevel-neutral",
            nested ? "pl-8" : "pl-2.5",
        ]}
    >
        <StatusDot size="md" tone={statusTone(row)} pulse={row.status === "running"} />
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
                    <span
                        class={row.status === "failed" ? "font-medium text-danger-soft-text" : ""}
                        title={row.statusDescription}>{row.statusLabel}</span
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
                    {formatDuration(now.getTime() - row.startedAt.getTime())}
                {:else if row.durationMs > 0}
                    {formatDuration(row.durationMs)}
                {:else}
                    <span class="text-on-surface-faint">—</span>
                {/if}
            </p>
            <p class="text-xs text-on-surface-faint" title={formatDateTime(row.startedAt)}>
                {formatAge(row.startedAt, now)} · {formatRunTime(row.startedAt, now)}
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
        class="flex w-full items-center gap-3 rounded-[3px] px-2.5 py-2 text-left hover:bevel-neutral"
    >
        <StatusDot size="md" tone={statusTone(head)} />
        <div class="min-w-0 flex-1">
            <p class="flex min-w-0 items-center gap-1.5 text-sm font-medium text-on-surface">
                <TaskRef runnerId={head.runnerId} name={head.name} />
                <span class="shrink-0 font-normal text-on-surface-faint tabular-nums"
                    >{head.number}</span
                >
                <ChevronRight
                    size={14}
                    class="shrink-0 text-on-surface-faint {expanded ? 'rotate-90' : ''}"
                />
            </p>
            <p class="flex min-w-0 items-center gap-1.5 text-xs text-on-surface-muted">
                {#if t}<t.icon size={12} class="shrink-0" />{/if}
                <span class="truncate">{t?.label ?? head.trigger}</span>
                <span class="text-on-surface-faint" aria-hidden="true">·</span>
                <span class="truncate"
                    >{head.trigger === "service" ? "restarted" : "all succeeded"}</span
                >
            </p>
        </div>
        <div class="shrink-0 text-right tabular-nums">
            <p class="font-mono text-sm text-on-surface">×{rest.length + 1}</p>
            <p class="text-xs text-on-surface-faint" title={formatDateTime(head.startedAt)}>
                {formatAge(head.startedAt, now)} · {formatRunTime(head.startedAt, now)}
            </p>
        </div>
    </button>
{/snippet}

<div class={["lift relative flex flex-col rounded-[3px]", fill && "lg:flex-1"]}>
    <Card padding="none" class="flex flex-1 flex-col" bodyClass="flex flex-1 flex-col">
        <div class="px-5 pt-6 pb-2">
            <PanelHead title="Recent runs" href="/runs" />
        </div>
        {#if loading && runs.length === 0}
            <div class="flex justify-center py-12"><Spinner /></div>
        {:else if runs.length === 0}
            <EmptyState title="No runs yet">
                {#snippet actions()}
                    {#if canCreate}
                        <LinkButton variant="secondary" size="sm" href="/tasks/new"
                            >New task</LinkButton
                        >
                    {/if}
                {/snippet}
            </EmptyState>
        {:else}
            <!-- Wide and full: absolute, so the list adds no height and the card
             takes the right column's. Rows that don't fit wrap into a second
             column, clipped off the right edge, so none is cut in half. The
             min height keeps 10 rows when the right column is short. -->
            <div class={["relative flex-1", fill && "lg:min-h-[35rem]"]}>
                <div
                    class={[
                        "px-2.5 pb-2.5 max-lg:[&>*:nth-child(n+11)]:hidden",
                        fill &&
                            "lg:absolute lg:inset-0 lg:flex lg:flex-col lg:flex-wrap lg:overflow-hidden lg:[&>*]:w-full",
                    ]}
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
                </div>
            </div>
        {/if}
    </Card>
</div>
