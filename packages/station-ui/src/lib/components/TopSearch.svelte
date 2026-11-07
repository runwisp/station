<!--
  The top bar's search: logs, plus tasks and runners to jump to. On a task's
  or runner's pages it starts scoped to that task or runner, shown as a chip
  that ✕ or Backspace in the empty field removes. The host fetches the
  suggestions (onQuery) and navigates; this only draws and handles keys.
  / or Ctrl/⌘+K focuses it.
-->
<script lang="ts" module>
    export interface TopSearchItem {
        label: string;
        sub?: string;
        href: string;
    }
</script>

<script lang="ts">
    import { tick } from "svelte";
    import { ListTodo, Search, Server, TextSearch, X } from "@lucide/svelte";
    import { Kbd } from "@runwisp/ui";

    interface Props {
        scope?: { kind: "task" | "runner"; label: string } | null;
        onClearScope?: () => void;
        /** Whether the user may search logs; without it only the jump rows show. */
        logs: boolean;
        tasks: TopSearchItem[];
        runners: TopSearchItem[];
        /** The typed text, on every change; the host answers with tasks and runners. */
        onQuery: (q: string) => void;
        onSearchLogs: (q: string, scoped: boolean) => void;
        onPick: (href: string) => void;
    }

    let { scope, onClearScope, logs, tasks, runners, onQuery, onSearchLogs, onPick }: Props =
        $props();

    type Option =
        { kind: "logs"; scoped: boolean } | { kind: "go"; item: TopSearchItem; runner: boolean };

    let query = $state("");
    let focused = $state(false);
    // Phones show an icon until the field is opened.
    let expanded = $state(false);
    let active = $state(0);
    let input: HTMLInputElement | undefined = $state();

    const q = $derived(query.trim());
    const groups = $derived.by(() => {
        const g: { label: string; options: Option[] }[] = [];
        if (logs) {
            const o: Option[] = [{ kind: "logs", scoped: !!scope }];
            if (scope) o.push({ kind: "logs", scoped: false });
            g.push({ label: "Logs", options: o });
        }
        const go = (items: TopSearchItem[], runner: boolean): Option[] =>
            items.map((item) => ({ kind: "go", item, runner }));
        if (tasks.length) g.push({ label: "Tasks", options: go(tasks, false) });
        if (runners.length) g.push({ label: "Runners", options: go(runners, true) });
        return g;
    });
    const options = $derived(groups.flatMap((g) => g.options));
    const open = $derived(focused && q !== "");

    $effect(() => {
        onQuery(q);
        active = 0;
    });

    function choose(o: Option | undefined) {
        if (!o) return;
        if (o.kind === "logs") onSearchLogs(q, o.scoped);
        else onPick(o.item.href);
        query = "";
        expanded = false;
        input?.blur();
    }

    function onkeydown(e: KeyboardEvent) {
        if (e.key === "ArrowDown" || e.key === "ArrowUp") {
            if (!options.length) return;
            e.preventDefault();
            const step = e.key === "ArrowDown" ? 1 : -1;
            active = (active + step + options.length) % options.length;
        } else if (e.key === "Enter") {
            e.preventDefault();
            if (q) choose(options[active]);
        } else if (e.key === "Escape") {
            query = "";
            expanded = false;
            input?.blur();
        } else if (e.key === "Backspace" && query === "" && scope) {
            onClearScope?.();
        }
    }

    async function focusField() {
        expanded = true;
        await tick();
        input?.focus();
        input?.select();
    }

    // / outside a text field, Ctrl/⌘+K anywhere.
    function onWindowKey(e: KeyboardEvent) {
        const t = e.target as HTMLElement | null;
        const typing = !!t && (t.isContentEditable || /^(INPUT|TEXTAREA|SELECT)$/.test(t.tagName));
        const k = (e.ctrlKey || e.metaKey) && e.key.toLowerCase() === "k";
        if (k || (e.key === "/" && !typing && !e.ctrlKey && !e.metaKey && !e.altKey)) {
            e.preventDefault();
            void focusField();
        }
    }

    function onfocusout(e: FocusEvent) {
        const root = e.currentTarget as HTMLElement;
        if (root.contains(e.relatedTarget as Node | null)) return;
        focused = false;
        expanded = false;
    }

    const optionId = (i: number) => `top-search-opt-${String(i)}`;
</script>

<svelte:window onkeydown={onWindowKey} />

<button
    type="button"
    onclick={focusField}
    class="text-on-surface-muted hover:bg-surface-sunken hover:text-primary rounded-sm p-2 md:hidden"
    aria-label="Search"
>
    <Search size={18} />
</button>

<div
    class="{expanded
        ? 'bg-surface-raised fixed inset-x-0 top-0 z-40 flex h-[52px] items-center px-3'
        : 'hidden'} md:relative md:inset-auto md:z-auto md:flex md:h-auto md:w-full md:max-w-xl md:bg-transparent md:px-0"
    {onfocusout}
>
    <div
        class="border-outline bg-surface focus-within:border-primary flex h-9 w-full items-center gap-2 rounded-md border px-2.5"
    >
        <Search size={15} class="text-on-surface-faint shrink-0" />
        {#if scope}
            <span
                class="bg-surface-sunken text-on-surface-muted border-outline-faint flex max-w-[45%] shrink-0 items-center gap-1 rounded-sm border py-0.5 pr-0.5 pl-1.5 text-xs"
            >
                <span class="text-on-surface-faint"
                    >{scope.kind === "task" ? "Task" : "Runner"}:</span
                >
                <span class="truncate font-mono">{scope.label}</span>
                <button
                    type="button"
                    onclick={() => {
                        onClearScope?.();
                        input?.focus();
                    }}
                    class="hover:bg-surface-raised hover:text-on-surface rounded-sm p-0.5"
                    aria-label="Search everywhere instead"
                >
                    <X size={12} />
                </button>
            </span>
        {/if}
        <input
            bind:this={input}
            bind:value={query}
            onfocus={() => (focused = true)}
            {onkeydown}
            type="search"
            role="combobox"
            aria-expanded={open}
            aria-controls="top-search-list"
            aria-activedescendant={open && options.length ? optionId(active) : undefined}
            aria-label="Search"
            autocomplete="off"
            spellcheck="false"
            placeholder={logs ? "Search logs, tasks, runners…" : "Find tasks and runners…"}
            class="text-on-surface placeholder:text-on-surface-faint min-w-0 flex-1 border-0 bg-transparent p-0 text-sm outline-none! focus:[box-shadow:none] [&::-webkit-search-cancel-button]:hidden"
        />
        {#if !focused}
            <Kbd keys="/" size="xs" tone="faint" class="hidden md:inline-flex" />
        {/if}
    </div>

    {#if open}
        <div
            id="top-search-list"
            role="listbox"
            class="border-outline bg-surface-overlay absolute inset-x-3 top-full z-50 mt-1 max-h-[70vh] overflow-y-auto rounded-md border py-1 shadow-lg md:inset-x-0"
        >
            {#each groups as group (group.label)}
                <div
                    class="text-2xs text-on-surface-faint px-3 pt-2 pb-1 font-mono font-medium tracking-[0.16em] uppercase"
                >
                    {group.label}
                </div>
                {#each group.options as o (o.kind === "logs" ? `logs:${String(o.scoped)}` : o.item.href)}
                    {@const i = options.indexOf(o)}
                    <button
                        type="button"
                        id={optionId(i)}
                        role="option"
                        aria-selected={i === active}
                        tabindex="-1"
                        onmousedown={(e) => e.preventDefault()}
                        onmousemove={() => (active = i)}
                        onclick={() => choose(o)}
                        class="flex w-full items-center gap-2.5 px-3 py-1.5 text-left text-sm {i ===
                        active
                            ? 'bg-surface-sunken text-on-surface'
                            : 'text-on-surface-muted'}"
                    >
                        {#if o.kind === "logs"}
                            <TextSearch size={15} class="text-on-surface-faint shrink-0" />
                            <span class="min-w-0 flex-1 truncate">
                                Search logs for <span class="text-on-surface font-mono">{q}</span>
                            </span>
                            <span class="text-on-surface-faint max-w-[45%] truncate text-xs">
                                {o.scoped && scope
                                    ? scope.kind === "task"
                                        ? "in this task"
                                        : "on this runner"
                                    : "everywhere"}
                            </span>
                        {:else}
                            {@const Icon = o.runner ? Server : ListTodo}
                            <Icon size={15} class="text-on-surface-faint shrink-0" />
                            <span class="min-w-0 flex-1 truncate">{o.item.label}</span>
                            {#if o.item.sub}
                                <span
                                    class="text-on-surface-faint max-w-[45%] truncate font-mono text-xs"
                                    >{o.item.sub}</span
                                >
                            {/if}
                        {/if}
                    </button>
                {/each}
            {:else}
                <div class="text-on-surface-faint px-3 py-2 text-sm">
                    No tasks or runners match.
                </div>
            {/each}
        </div>
    {/if}
</div>
