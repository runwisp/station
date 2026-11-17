<!--
  Find in this run's log. The console only renders the lines in view, so the
  browser's own find can't see the rest; this asks the station (which greps
  the stored log, or has the runner grep its copy) and steps the console's
  highlight through the matching lines.
-->
<script lang="ts">
    import { ChevronDown, ChevronUp, X, LoaderCircle } from "@lucide/svelte";
    import { onMount } from "svelte";
    import type { LogFindResult as FindResult } from "./types.js";

    interface Props {
        search: (query: string) => Promise<FindResult>;
        /** Scroll the console to this line and flash it. */
        onJump: (line: number | null) => void;
        onClose: () => void;
    }

    let { search, onJump, onClose }: Props = $props();

    let input: HTMLInputElement | undefined = $state();
    let query = $state("");
    let result = $state<FindResult | null>(null);
    let failed = $state(false);
    let busy = $state(false);
    let index = $state(0);

    onMount(() => input?.focus());

    // Debounced: a search is a station (or runner) round-trip.
    let timer: ReturnType<typeof setTimeout> | undefined;
    let seq = 0;
    $effect(() => {
        const q = query.trim();
        clearTimeout(timer);
        if (!q) {
            result = null;
            failed = false;
            onJump(null);
            return;
        }
        timer = setTimeout(async () => {
            const mine = ++seq;
            busy = true;
            try {
                const res = await search(q);
                if (mine !== seq) return;
                result = res;
                failed = false;
                index = 0;
                onJump(res.lines[0] ?? null);
            } catch {
                if (mine !== seq) return;
                result = null;
                failed = true;
            } finally {
                if (mine === seq) busy = false;
            }
        }, 250);
        return () => clearTimeout(timer);
    });

    function step(by: number) {
        const n = result?.lines.length ?? 0;
        if (!n) return;
        index = (index + by + n) % n;
        onJump(result!.lines[index]);
    }

    function onkeydown(e: KeyboardEvent) {
        if (e.key === "Enter") {
            e.preventDefault();
            step(e.shiftKey ? -1 : 1);
        } else if (e.key === "Escape") {
            e.preventDefault();
            e.stopPropagation();
            onClose();
        }
    }

    const count = $derived.by(() => {
        if (failed) return "Search failed";
        if (!result) return "";
        const n = result.lines.length;
        if (!n) return "No matches";
        return `${index + 1} of ${n}${result.more ? "+" : ""}`;
    });
</script>

<div
    class="border-outline bg-surface-raised absolute top-2 right-4 z-20 flex items-center gap-1 rounded-md border py-1 pr-1 pl-2.5 shadow-lg"
    role="search"
>
    <input
        bind:this={input}
        bind:value={query}
        {onkeydown}
        type="search"
        placeholder="Find in log"
        aria-label="Find in log"
        class="text-on-surface placeholder:text-on-surface-faint w-44 border-0 bg-transparent p-0 text-sm focus:ring-0 sm:w-56"
    />
    <span
        class="min-w-16 text-right font-mono text-[11px] tabular-nums {failed
            ? 'text-danger'
            : 'text-on-surface-faint'}"
        aria-live="polite"
    >
        {#if busy}<LoaderCircle size={12} class="ml-auto animate-spin" />{:else}{count}{/if}
    </span>
    <button
        type="button"
        class="text-on-surface-muted hover:bg-surface-sunken hover:text-on-surface cursor-pointer rounded-[3px] p-1 disabled:cursor-default disabled:opacity-40"
        aria-label="Previous match"
        title="Previous match (Shift+Enter)"
        disabled={!result?.lines.length}
        onclick={() => step(-1)}><ChevronUp size={15} /></button
    >
    <button
        type="button"
        class="text-on-surface-muted hover:bg-surface-sunken hover:text-on-surface cursor-pointer rounded-[3px] p-1 disabled:cursor-default disabled:opacity-40"
        aria-label="Next match"
        title="Next match (Enter)"
        disabled={!result?.lines.length}
        onclick={() => step(1)}><ChevronDown size={15} /></button
    >
    <button
        type="button"
        class="text-on-surface-muted hover:bg-surface-sunken hover:text-on-surface cursor-pointer rounded-[3px] p-1"
        aria-label="Close find"
        title="Close (Esc)"
        onclick={onClose}><X size={15} /></button
    >
</div>
