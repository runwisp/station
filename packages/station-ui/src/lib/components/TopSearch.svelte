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

