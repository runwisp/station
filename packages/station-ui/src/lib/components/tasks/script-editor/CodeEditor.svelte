<script lang="ts">
    import { onDestroy, onMount } from "svelte";
    import { CodeXml, Copy, WandSparkles } from "@lucide/svelte";
    import { copyText } from "@runwisp/ui";
    import {
        EditorView,
        placeholder as placeholderExt,
        lineNumbers,
        highlightActiveLine,
        highlightActiveLineGutter,
        keymap,
    } from "@codemirror/view";
    import { defaultKeymap, history, historyKeymap, indentWithTab } from "@codemirror/commands";
    import { EditorState, Compartment } from "@codemirror/state";
    import { oneDark } from "@codemirror/theme-one-dark";
    import { json } from "@codemirror/lang-json";
    import { StreamLanguage } from "@codemirror/language";
    import { shell } from "@codemirror/legacy-modes/mode/shell";

    type Language = "shell" | "json" | "text";

    interface Props {
        value?: string;
        label?: string;
        hint?: string;
        language?: Language;
        readonly?: boolean;
        rows?: number;
        placeholder?: string;
    }

    let {
        value = $bindable(),
        label,
        hint,
        language = "text",
        readonly = false,
        rows = 12,
        placeholder,
    }: Props = $props();

    const id = "code-editor-" + Math.random().toString(36).slice(2, 9);

    let element = $state<HTMLElement | null>(null);
    let view = $state<EditorView | null>(null);

    const languageConf = new Compartment();
    const readOnlyConf = new Compartment();
    const placeholderConf = new Compartment();

    const getLanguageExtension = (lang: Language) => {
        switch (lang) {
            case "json":
                return json();
            case "shell":
                return StreamLanguage.define(shell);
            default:
                return [];
        }
    };

    onMount(() => {
        if (!element) return;

        view = new EditorView({
            parent: element,
            state: EditorState.create({
                doc: value ?? "",
                extensions: [
                    // Without a keymap, Enter and undo fell to the browser's
                    // contenteditable, which mangles blank lines at the end.
                    history(),
                    keymap.of([...defaultKeymap, ...historyKeymap, indentWithTab]),
                    lineNumbers(),
                    highlightActiveLine(),
                    highlightActiveLineGutter(),
                    oneDark,
                    EditorView.theme({
                        "&": {
                            height: "100%",
                            fontSize: "0.875rem",
                            // Corners are clipped by the container's rounded-[3px] +
                            // overflow-hidden; the editor body must not round itself.
                            borderRadius: "0",
                            overflow: "hidden",
                            backgroundColor: "var(--color-mist-950)",
                        },
                        ".cm-scroller": {
                            fontFamily: "var(--font-mono, monospace)",
                            lineHeight: "1.5",
                            overflow: "auto",
                        },
                        ".cm-gutters": {
                            backgroundColor: "var(--color-mist-950)",
                            borderRight: "1px solid var(--color-mist-800)",
                            color: "var(--color-on-surface-muted)",
                        },
                        ".cm-content": {
                            padding: "0.75rem 0",
                        },
                        "&.cm-focused": {
                            outline: "none",
                        },
                        ".cm-activeLine": {
                            backgroundColor: "var(--color-mist-900)",
                        },
                        ".cm-activeLineGutter": {
                            backgroundColor: "var(--color-mist-900)",
                        },
                    }),
                    languageConf.of(getLanguageExtension(language)),
                    readOnlyConf.of([
                        EditorState.readOnly.of(readonly),
                        EditorView.editable.of(!readonly),
                    ]),
                    placeholderConf.of(placeholder ? placeholderExt(placeholder) : []),
                    EditorView.contentAttributes.of({ "aria-describedby": `${id}-tab-hint` }),
                    EditorView.updateListener.of((update) => {
                        if (update.docChanged) {
                            const newValue = update.state.doc.toString();
                            if (newValue !== value) {
                                value = newValue;
                            }
                        }
                    }),
                ],
            }),
        });
    });

    // An editor mounted inside a hidden or not-yet-laid-out panel (a tab, a
    // collapsed section) measures its lines as zero-height, and the line-number
    // gutter stays squashed until something resizes the page. Re-measure once
    // it actually becomes visible.
    let visibility: IntersectionObserver | undefined;
    onMount(() => {
        if (!element) return;
        visibility = new IntersectionObserver((entries) => {
            if (entries.some((e) => e.isIntersecting)) view?.requestMeasure();
        });
        visibility.observe(element);
    });

    onDestroy(() => {
        visibility?.disconnect();
        view?.destroy();
    });

    $effect(() => {
        if (!view) return;

        const currentValue = view.state.doc.toString();
        if (value !== currentValue) {
            const transaction = view.state.update({
                changes: { from: 0, to: currentValue.length, insert: value ?? "" },
            });
            view.dispatch(transaction);
        }

        view.dispatch({
            effects: languageConf.reconfigure(getLanguageExtension(language)),
        });

        view.dispatch({
            effects: readOnlyConf.reconfigure([
                EditorState.readOnly.of(readonly),
                EditorView.editable.of(!readonly),
            ]),
        });

        view.dispatch({
            effects: placeholderConf.reconfigure(placeholder ? placeholderExt(placeholder) : []),
        });
    });

    async function copyToClipboard() {
        await copyText(value ?? "");
    }

    function formatJson() {
        if (language !== "json") return;
        try {
            const parsed = JSON.parse(value ?? "");
            value = JSON.stringify(parsed, null, 2);
        } catch {
            // Invalid JSON stays as typed.
        }
    }

    // From value, not view.state.doc.lines: the view is not reactive.
    const lineCount = $derived(Math.max(1, (value ?? "").split("\n").length));
</script>

<div class="flex min-h-0 flex-col space-y-1.5" style:min-height="{rows * 1.5}rem">
    {#if label}
        <div class="flex shrink-0 items-center justify-between gap-3">
            <label for={id} class="text-on-surface block text-sm font-medium">{label}</label>
            <div class="flex items-center gap-1">
                {#if language === "json"}
                    <button
                        type="button"
                        class="bevel-neutral text-on-surface hover:bevel-primary hover:text-primary inline-flex items-center gap-1 rounded-[3px] px-2 py-1 text-xs font-medium disabled:opacity-50"
                        disabled={readonly}
                        onclick={formatJson}
                        title="Format JSON"
                    >
                        <WandSparkles size={14} class="text-on-surface-muted" />
                        Format
                    </button>
                {/if}
                <button
                    type="button"
                    class="bevel-neutral text-on-surface hover:bevel-primary hover:text-primary inline-flex items-center gap-1 rounded-[3px] px-2 py-1 text-xs font-medium"
                    onclick={copyToClipboard}
                    title="Copy"
                >
                    <Copy size={14} class="text-on-surface-muted" />
                    Copy
                </button>
            </div>
        </div>
    {/if}

    <div
        class="group/editor border-outline flex min-h-0 flex-1 flex-col overflow-hidden rounded-[3px] border bg-mist-950"
        data-language={language}
    >
        <div
            class="flex shrink-0 items-center justify-between border-b border-mist-800 bg-mist-950 px-4 py-2"
        >
            <div class="flex items-center gap-2">
                <CodeXml size={16} class="text-on-surface-faint" />
                <span class="text-on-surface-faint text-xs font-medium tracking-wider uppercase">
                    {language}
                </span>
                <span class="text-on-surface-muted text-xs"
                    >· {lineCount} {lineCount === 1 ? "line" : "lines"}</span
                >
            </div>
            {#if !readonly}
                <!-- Tab indents here (indentWithTab), so say how to Tab out. -->
                <span
                    id="{id}-tab-hint"
                    class="text-on-surface-faint hidden text-xs group-focus-within/editor:inline"
                >
                    Esc then Tab to leave
                </span>
            {:else}
                <span
                    class="text-on-surface-faint rounded-[3px] border border-mist-800 bg-mist-900 px-2 py-0.5 text-xs"
                >
                    Read-only
                </span>
            {/if}
        </div>

        <div class="relative min-h-0 flex-1">
            <div bind:this={element} class="h-full w-full"></div>
        </div>
    </div>

    {#if hint}
        <p class="text-on-surface-muted shrink-0 text-sm">{hint}</p>
    {/if}
</div>
