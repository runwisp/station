<!--
  Search over the built-in docs: a search bar (in the docs header signed out,
  atop the sidebar inside the app shell), Ctrl/⌘+K or / from anywhere on the
  page. Hits are heading sections and link to their anchor.
-->
<script lang="ts">
    import { goto } from "$app/navigation";
    import { Search } from "@lucide/svelte";
    import { Kbd, Modal } from "@runwisp/ui";
    import { isTypingTarget } from "@runwisp/ui/utils/typing-target.js";
    import { searchDocs } from "#lib/docs.js";
    import type { DocHit } from "#lib/docs-search.js";

    let { class: className = "" }: { class?: string } = $props();

    let open = $state(false);
    let query = $state("");
    let active = $state(0);
    const hits = $derived(searchDocs(query));
    const mac = typeof navigator !== "undefined" && /mac/i.test(navigator.userAgent);

    const href = (h: DocHit) => `/docs/${h.page.slug}${h.id ? `#${h.id}` : ""}`;

    function onWindowKeydown(e: KeyboardEvent) {
        const k = e.key.toLowerCase() === "k" && (e.metaKey || e.ctrlKey);
        if (k || (e.key === "/" && !isTypingTarget(e.target))) {
            e.preventDefault();
            open = true;
        }
    }

    function onInputKeydown(e: KeyboardEvent) {
        if (e.key === "ArrowDown" || e.key === "ArrowUp") {
            e.preventDefault();
            const step = e.key === "ArrowDown" ? 1 : -1;
            active = Math.max(0, Math.min(hits.length - 1, active + step));
            document.getElementById(`docs-hit-${active}`)?.scrollIntoView({ block: "nearest" });
        } else if (e.key === "Enter" && hits[active]) {
            e.preventDefault();
            open = false;
            void goto(href(hits[active]));
        }
    }

    const selectAll = (node: HTMLInputElement) => node.select();
</script>

<svelte:window onkeydown={onWindowKeydown} />

<button
    type="button"
    onclick={() => (open = true)}
    class="{className} flex items-center gap-2 rounded-[3px] border border-outline bg-surface-raised px-3 py-2 text-sm text-on-surface-muted shadow-xs hover:border-primary hover:text-on-surface"
>
    <Search size={15} class="shrink-0" />
    <span class="flex-1 text-left whitespace-nowrap">Search docs</span>
    <Kbd keys={[mac ? "⌘" : "Ctrl", "K"]} size="xs" tone="faint" class="max-sm:hidden" />
</button>

<Modal bind:open size="xl" class="max-h-[80vh]! self-start sm:mt-[8vh]">
    {#snippet header()}
        <label class="flex items-center gap-3 border-b border-outline pb-4">
            <Search size={18} class="shrink-0 text-on-surface-faint" />
            <span class="sr-only">Search docs</span>
            <input
                use:selectAll
                bind:value={query}
                oninput={() => (active = 0)}
                onkeydown={onInputKeydown}
                type="search"
                placeholder="Search docs"
                autocomplete="off"
                spellcheck="false"
                role="combobox"
                aria-expanded={hits.length > 0}
                aria-controls="docs-hits"
                aria-activedescendant={hits.length ? `docs-hit-${active}` : undefined}
                class="w-full border-0 bg-transparent p-0 text-base text-on-surface outline-none placeholder:text-on-surface-faint focus:ring-0"
            />
            <Kbd keys="Esc" size="xs" tone="faint" />
        </label>
    {/snippet}

    {#if hits.length}
        <ul id="docs-hits" role="listbox" aria-label="Results" class="flex flex-col gap-1">
            {#each hits as h, i (`${h.page.slug}#${h.id}`)}
                <li id="docs-hit-{i}" role="option" aria-selected={i === active}>
                    <a
                        href={href(h)}
                        onclick={() => (open = false)}
                        onmousemove={() => (active = i)}
                        class="hit block rounded-[3px] px-3 py-2 {i === active
                            ? 'bevel-primary'
                            : ''}"
                    >
                        <span class="block font-mono text-sm font-semibold text-on-surface">
                            {#if h.id}<span class="font-normal text-on-surface-faint"
                                    >{h.page.title} ›
                                </span>{/if}
                            <!-- eslint-disable-next-line svelte/no-at-html-tags -- escaped in searchDocs -->
                            {@html h.heading}
                        </span>
                        {#if h.excerpt}
                            <span class="mt-0.5 block text-sm text-on-surface-muted">
                                <!-- eslint-disable-next-line svelte/no-at-html-tags -- escaped in searchDocs -->
                                {@html h.excerpt}
                            </span>
                        {/if}
                    </a>
                </li>
            {/each}
        </ul>
    {:else if query.trim()}
        <p class="py-6 text-center text-sm text-on-surface-muted">
            No results for “{query.trim()}”
        </p>
    {:else}
        <p class="py-6 text-center text-sm text-on-surface-faint">
            Search every page of these docs
        </p>
    {/if}
</Modal>

<style>
    .hit :global(mark) {
        border-radius: 2px;
        background: var(--rw-primary-soft);
        color: var(--rw-primary-active);
        font-weight: 600;
    }
    :global(:root.dark) .hit :global(mark) {
        color: var(--rw-primary);
    }
</style>
