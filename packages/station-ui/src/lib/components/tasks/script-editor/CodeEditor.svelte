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
    } from "@codemirror/view";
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
                    lineNumbers(),
                    highlightActiveLine(),
                    highlightActiveLineGutter(),
                    oneDark,
                    EditorView.theme({
                        "&": {
                            height: "100%",
                            fontSize: "0.875rem",
                            // Corners are clipped by the container's rounded-md +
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

