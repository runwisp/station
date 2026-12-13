<!--
  Completes ${NAME} in the inputs, textareas and code editors inside it:
  typing ${ lists the variable names; arrows move, Enter or Tab puts one in,
  Esc closes.
-->
<script lang="ts">
    import type { Snippet } from "svelte";
    import { Lock } from "@lucide/svelte";
    import { EditorView } from "@codemirror/view";

    let { names, children }: { names: { name: string; secret: boolean }[]; children: Snippet } =
        $props();

    type Field = HTMLInputElement | HTMLTextAreaElement;
    let open = $state<{
        target: Field | EditorView;
        from: number;
        to: number;
        query: string;
        x: number;
        y: number;
    } | null>(null);
    let index = $state(0);
    const matches = $derived(
        open ? names.filter((n) => n.name.toLowerCase().startsWith(open!.query.toLowerCase())) : [],
    );

    const QUERY = /\$\{([A-Za-z0-9_]*)$/;
    const MENU_KEYS = new Set(["ArrowUp", "ArrowDown", "Enter", "Tab", "Escape"]);

    function show(target: Field | EditorView, before: string, caret: number, x: number, y: number) {
        const m = QUERY.exec(before);
        if (!m) return (open = null);
        if (open?.query !== m[1]) index = 0;
        open = { target, from: caret - m[0].length, to: caret, query: m[1]!, x, y };
    }

    // After a key lands (a code editor applies it late, so not on keydown).
    function check(e: KeyboardEvent) {
        if (MENU_KEYS.has(e.key) || names.length === 0) return;
        const t = e.target;
        if (t instanceof HTMLInputElement || t instanceof HTMLTextAreaElement) {
            const caret = t.selectionStart ?? 0;
            const r = t.getBoundingClientRect();
            if (t.selectionEnd === caret) show(t, t.value.slice(0, caret), caret, r.left, r.bottom);
            else open = null;
            return;
        }
        const root = t instanceof HTMLElement ? t.closest<HTMLElement>(".cm-editor") : null;
        const view = root && EditorView.findFromDOM(root);
        if (!view) return;
        const { head, empty } = view.state.selection.main;
        const at = view.coordsAtPos(head);
        if (empty && at)
            show(
                view,
                view.state.sliceDoc(view.state.doc.lineAt(head).from, head),
                head,
                at.left,
                at.bottom,
            );
        else open = null;
    }

    function pick(name: string) {
        if (!open) return;
        const { target, from, to } = open;
        const text = "${" + name + "}";
        open = null;
        if (target instanceof EditorView) {
            target.dispatch({
                changes: { from, to, insert: text },
                selection: { anchor: from + text.length },
            });
            target.focus();
        } else {
            target.setRangeText(text, from, to, "end");
            // Tells the field's binding about the new value.
            target.dispatchEvent(new Event("input", { bubbles: true }));
            target.focus();
        }
    }

    function keydown(e: KeyboardEvent) {
        const n = matches.length;
        if (!open || n === 0 || !MENU_KEYS.has(e.key)) return;
        if (e.key === "ArrowDown") index = (index + 1) % n;
        else if (e.key === "ArrowUp") index = (index - 1 + n) % n;
        else if (e.key === "Escape") open = null;
        else pick(matches[index]!.name);
        // Before the field (or code editor) acts on the key.
        e.preventDefault();
        e.stopPropagation();
    }

    function listen(el: HTMLElement) {
        const close = () => (open = null);
        el.addEventListener("keydown", keydown, true);
        el.addEventListener("keyup", check);
        el.addEventListener("focusout", close);
        return () => {
            el.removeEventListener("keydown", keydown, true);
            el.removeEventListener("keyup", check);
            el.removeEventListener("focusout", close);
        };
    }
</script>

<div {@attach listen}>
    {@render children()}
</div>

{#if open && matches.length > 0}
    <ul
        role="listbox"
        aria-label="Variables"
        class="frost frost-raised shadow-float fixed z-50 max-h-56 min-w-48 overflow-auto rounded-[3px] border py-1 text-sm"
        style:left="{open.x}px"
        style:top="{open.y + 4}px"
    >
        {#each matches as n, i (n.name)}
            <li
                role="option"
                aria-selected={i === index}
                class="flex cursor-pointer items-center gap-2 px-3 py-1 font-mono {i === index
                    ? 'bg-surface-sunken text-on-surface'
                    : 'text-on-surface-muted'}"
                onmousedown={(e) => {
                    // Keeps the field focused, so the pick goes into it.
                    e.preventDefault();
                    pick(n.name);
                }}
                onmouseenter={() => (index = i)}
            >
                {n.name}
                {#if n.secret}<Lock size={12} class="ml-auto" aria-label="Secret" />{/if}
            </li>
        {/each}
    </ul>
{/if}
