<script lang="ts">
    import { untrack, type Component } from "svelte";
    import { Button, Alert, AlertDialog, Dropdown, Modal, Tooltip, copyText } from "@runwisp/ui";
    import CodeEditor from "./script-editor/CodeEditor.svelte";
    import { Copy, RotateCcw, Container, Terminal, Globe, Layers, Braces } from "@lucide/svelte";

    import ExecutionShell from "./script-editor/executions/ExecutionShell.svelte";
    import ExecutionContainerComponent from "./script-editor/executions/container/ExecutionContainer.svelte";
    import ExecutionHttp from "./script-editor/executions/ExecutionHttp.svelte";
    import ExecutionCompose from "./script-editor/executions/ExecutionCompose.svelte";

    import {
        taskExecutionSchema,
        type TaskExecution as TaskExecutionSchema,
        type TaskExecutionType,
    } from "./task-script-schema.js";

    type ExecutionAvailability = Partial<
        Record<TaskExecutionType, { disabled?: boolean; reason?: string }>
    >;

    interface Props {
        value?: string;
        readonly?: boolean;
        class?: string;
        executionAvailability?: ExecutionAvailability;
        /** Recommend the container backend; only when the runner advertises it. */
        recommendContainer?: boolean;
        showJsonPreview?: boolean;
        /** Replaces the menu's "Reset to default" (a runwisp.toml task goes back to its TOML). */
        revert?: { label: string; run: () => void };
    }

    let {
        value = $bindable(),
        readonly = false,
        class: className = "",
        executionAvailability = {},
        recommendContainer = false,
        showJsonPreview = false,
        revert,
    }: Props = $props();

    // Scripts default to POSIX sh: a container runs them with /bin/sh and the
    // default Alpine image has no bash.
    const DEFAULT_SCRIPT = '#!/bin/sh\nset -eu\n\necho "Hello from RunWisp"';
    const DEFAULTS: Record<TaskExecutionType, TaskExecutionSchema> = {
        container: {
            type: "container",
            script: DEFAULT_SCRIPT,
            baseImage: "alpine",
            blocks: [],
            env: [],
            volumes: [],
            ports: [],
        },
        shell: {
            type: "shell",
            script: DEFAULT_SCRIPT,
        },
        http: {
            type: "http",
            method: "POST",
            url: "https://api.example.com/v1/tasks",
            headers: [{ key: "Authorization", value: "Bearer ${TOKEN}" }],
            body: { kind: "json", json: '{\n  "hello": "world"\n}' },
        },
        compose: {
            type: "compose",
            file: "docker-compose.yml",
            projectName: "",
            service: "",
            mode: "run",
        },
    };

    // Container is the default backend only on a runner known to run it; a
    // runner without Docker, or one that never connected, starts on Shell.
    const defaultType = $derived<TaskExecutionType>(
        recommendContainer && !executionAvailability.container?.disabled ? "container" : "shell",
    );
    let draft = $state<TaskExecutionSchema>(structuredClone(DEFAULTS[untrack(() => defaultType)]));
    let parseError = $state<string | null>(null);
    let draftDriven = $state(false);
    let jsonPreviewOpen = $derived(showJsonPreview);

    function tryParse(
        text: string,
    ): { ok: true; data: TaskExecutionSchema } | { ok: false; error: string } {
        if (!text.trim()) return { ok: false, error: "Empty JSON" };
        try {
            const parsed = taskExecutionSchema.safeParse(JSON.parse(text));
            if (!parsed.success)
                return {
                    ok: false,
                    error: parsed.error.issues[0]?.message ?? "Invalid task definition JSON",
                };
            return { ok: true, data: parsed.data };
        } catch (err) {
            return { ok: false, error: err instanceof Error ? err.message : "Invalid JSON" };
        }
    }

    // Sync draft → value when user edits via form controls
    $effect.pre(() => {
        if (readonly || !draftDriven) return;
        const next = JSON.stringify(draft, null, 2);
        if (value !== next) value = next;
    });

    // Parse external value → draft
    // draft reads are untracked to avoid a reactive cycle: draft→value→draft.
    $effect(() => {
        const text = (value ?? "").trim();
        const draftJson = untrack(() => JSON.stringify(draft, null, 2).trim());
        if (text === draftJson) return;

        if (!text) {
            parseError = null;
            draftDriven = true;
            draft = structuredClone(DEFAULTS[untrack(() => defaultType)]);
            return;
        }

        const result = tryParse(text);
        if (!result.ok) {
            parseError = result.error;
            draftDriven = false;
            return;
        }

        parseError = null;
        draftDriven = true;
        untrack(() => {
            if (JSON.stringify(draft) !== JSON.stringify(result.data)) {
                draft = result.data;
            }
        });
    });

    const TYPES: { id: TaskExecutionType; label: string; icon: Component }[] = [
        { id: "container", label: "Container", icon: Container },
        { id: "shell", label: "Shell (Host)", icon: Terminal },
        { id: "http", label: "HTTP", icon: Globe },
        { id: "compose", label: "Compose", icon: Layers },
    ];
    // Why a type can't be picked, or undefined when it can. Read-only shows
    // the current type and locks the rest.
    function unavailableReason(type: TaskExecutionType): string | undefined {
        if (type === draft.type) return undefined;
        const entry = executionAvailability[type];
        if (entry?.disabled) return entry.reason || "This runner can't run it.";
        if (readonly) return "You can view this task but not edit it.";
        return undefined;
    }
    // The greyed-out type the user clicked; the dialog says why it's off.
    let explained = $state<(typeof TYPES)[number] | null>(null);
    const explainedReason = $derived(explained ? unavailableReason(explained.id) : undefined);

    const disabledReason = $derived.by(() => {
        const entry = executionAvailability[draft.type];
        return entry?.disabled ? entry.reason : undefined;
    });

    // Switching type or resetting replaces the whole draft with defaults, so
    // ask first unless the draft is still the untouched default. The container
    // editor writes a generated `dockerfile` into the draft; it is derived from
    // the other fields, so it is left out of the comparison.
    let discardOpen = $state(false);
    let pendingApply: (() => void) | null = null;
    function isDefaultDraft(): boolean {
        const { dockerfile: _derived, ...rest } = draft as TaskExecutionSchema & {
            dockerfile?: string;
        };
        return JSON.stringify(rest) === JSON.stringify(DEFAULTS[draft.type]);
    }
    function confirmDiscard(apply: () => void) {
        if (isDefaultDraft()) {
            apply();
            return;
        }
        pendingApply = apply;
        discardOpen = true;
    }

    function setExecutionType(next: string) {
        const type = next as TaskExecutionType;
        if (type === draft.type || !DEFAULTS[type]) return;
        const t = TYPES.find((t) => t.id === type);
        if (unavailableReason(type)) {
            explained = t ?? null;
            return;
        }
        confirmDiscard(() => {
            draftDriven = true;
            draft = structuredClone(DEFAULTS[type]);
        });
    }

    function switchToContainer() {
        draftDriven = true;
        if (draft.type === "shell") {
            // Carry the script over
            draft = {
                ...structuredClone(DEFAULTS.container),
                script: draft.script,
            } as TaskExecutionSchema;
        } else {
            draft = structuredClone(DEFAULTS.container);
        }
    }

    function resetToDefault() {
        confirmDiscard(() => {
            parseError = null;
            draftDriven = true;
            draft = structuredClone(DEFAULTS[defaultType]);
        });
    }

    // Picking another runner can disable the backend an untouched draft uses.
    $effect(() => {
        const type = defaultType;
        if (readonly || !executionAvailability[untrack(() => draft.type)]?.disabled) return;
        if (!untrack(isDefaultDraft)) return;
        draftDriven = true;
        draft = structuredClone(DEFAULTS[type]);
    });
</script>

<div class="space-y-4 {className}">
    <div class="flex items-center justify-between gap-3">
        <div class="text-on-surface-muted text-sm">
            Define how this task runs.{recommendContainer
                ? " Container is recommended for most use cases."
                : ""}
        </div>
        <!-- The JSON is for the API and the TOML, not everyday editing, so it
             lives in the overflow menu with Reset. -->
        <Dropdown
            triggerLabel="Script actions"
            items={[
                { label: "Copy JSON", icon: Copy, onClick: () => copyText(value ?? "") },
                {
                    label: jsonPreviewOpen ? "Hide output JSON" : "Show output JSON",
                    icon: Braces,
                    onClick: () => (jsonPreviewOpen = !jsonPreviewOpen),
                },
                ...(readonly
                    ? []
                    : [
                          { divider: true },
                          {
                              label: revert?.label ?? "Reset to default",
                              icon: RotateCcw,
                              onClick: revert?.run ?? resetToDefault,
                          },
                      ]),
            ]}
        />
    </div>

    {#if parseError}
        <Alert variant="warning" title="This task JSON is not supported by the editor">
            <div class="space-y-2">
                <div>{parseError}</div>
                <div class="text-on-surface-muted">
                    The editor will not overwrite it until you start fresh.
                </div>
            </div>
            {#snippet actions()}
                <Button variant="primary" size="sm" onclick={resetToDefault} disabled={readonly}>
                    Start fresh
                </Button>
            {/snippet}
        </Alert>
    {/if}

    <div class="border-outline bg-surface-raised rounded-md border p-4 shadow-sm">
        <!-- Not the shared Tabs: a greyed-out type here stays hoverable and
             clickable, so it can say why it's off (tooltip, then a dialog). -->
        <div
            class="border-outline bg-surface-sunken flex flex-wrap gap-1 rounded-[4px] border p-1"
            role="radiogroup"
            aria-label="Execution type"
        >
            {#each TYPES as t (t.id)}
                {@const Icon = t.icon}
                {@const active = draft.type === t.id}
                {@const reason = unavailableReason(t.id)}
                {#snippet typeButton()}
                    <button
                        type="button"
                        role="radio"
                        aria-checked={active}
                        aria-disabled={reason ? true : undefined}
                        class={[
                            "inline-flex items-center justify-center gap-2 rounded-[3px] px-4 py-2.5 font-mono text-sm",
                            active
                                ? "bg-primary-soft text-primary-soft-text"
                                : "text-on-surface-muted",
                            reason ? "cursor-help opacity-50" : !active && "hover:text-primary",
                        ]}
                        onclick={() => setExecutionType(t.id)}
                    >
                        <Icon size={16} class={active ? "text-primary" : "text-on-surface-faint"} />
                        <span>{t.label}</span>
                    </button>
                {/snippet}
                {#if reason}
                    <Tooltip content={reason} wide>{@render typeButton()}</Tooltip>
                {:else}
                    {@render typeButton()}
                {/if}
            {/each}
        </div>

        {#if disabledReason}
            <div
                class="border-warning-soft-border bg-warning-soft text-warning-soft-text mt-3 rounded-md border px-3 py-2 text-sm"
            >
                {disabledReason}
            </div>
        {/if}

        <div class="mt-4">
            {#if draft.type === "container"}
                <ExecutionContainerComponent bind:execution={draft} {readonly} />
            {:else if draft.type === "shell"}
                <ExecutionShell
                    bind:execution={draft}
                    {readonly}
                    onSwitchToContainer={recommendContainer ? switchToContainer : undefined}
                />
            {:else if draft.type === "http"}
                <ExecutionHttp bind:execution={draft} {readonly} />
            {:else if draft.type === "compose"}
                <ExecutionCompose bind:execution={draft} {readonly} />
            {/if}
        </div>
    </div>

    {#if jsonPreviewOpen}
        <div class="space-y-2">
            <div class="flex items-center justify-between gap-3">
                <div class="text-on-surface text-sm font-medium">Output JSON</div>
                <button
                    type="button"
                    class="border-outline bg-surface-raised text-on-surface hover:bg-surface-sunken rounded-md border px-2 py-1 text-xs font-medium shadow-sm"
                    onclick={() => (jsonPreviewOpen = false)}
                >
                    Hide
                </button>
            </div>
            <CodeEditor value={value ?? ""} language="json" readonly rows={10} />
        </div>
    {/if}
</div>

<AlertDialog
    bind:open={discardOpen}
    title="Replace the current script?"
    description="This swaps your edits for a fresh default. Unsaved changes to the script are lost."
    confirmLabel="Replace"
    onConfirm={() => pendingApply?.()}
/>

<Modal
    open={explained !== null}
    title={`${explained?.label ?? ""} isn't available`}
    size="sm"
    onClose={() => (explained = null)}
>
    <div class="text-on-surface-muted space-y-2 text-sm">
        <p>{explainedReason}</p>
        {#if explained && executionAvailability[explained.id]?.disabled}
            <p>
                A runner reports what it can run each time it connects. Fix this on the runner's
                host, then restart its daemon to offer {explained.label} here.
            </p>
        {/if}
    </div>
    {#snippet footer()}
        <Button variant="primary" onclick={() => (explained = null)}>OK</Button>
    {/snippet}
</Modal>
