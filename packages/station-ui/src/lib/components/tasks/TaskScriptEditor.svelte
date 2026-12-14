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
        EXECUTION_DEFAULTS as DEFAULTS,
        parseExecution,
        scriptProblem,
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
        /** The task's variables, offered as ${NAME} in an HTTP request. */
        variableNames?: { name: string; secret: boolean }[];
    }

    let {
        value = $bindable(),
        readonly = false,
        class: className = "",
        executionAvailability = {},
        recommendContainer = false,
        showJsonPreview = false,
        revert,
        variableNames = [],
    }: Props = $props();

    // Container is the default backend only on a runner known to run it; a
    // runner without Docker, or one that never connected, starts on Shell.
    const defaultType = $derived<TaskExecutionType>(
        recommendContainer && !executionAvailability.container?.disabled ? "container" : "shell",
    );
    let draft = $state<TaskExecutionSchema>(structuredClone(DEFAULTS[untrack(() => defaultType)]));
    // Switching where a script runs keeps the script, and stashes the side it
    // leaves so switching back restores its image, packages or shell settings.
    // Only the side in the draft is saved.
    let stash: Partial<Record<"container" | "shell", TaskExecutionSchema>> = {};
    let parseError = $state<string | null>(null);
    // The container image is the task's or the user's choice: the editor only
    // suggests one from the script (and switches to it) on a fresh draft.
    let imagePicked = $state(false);
    function fresh(type: TaskExecutionType): TaskExecutionSchema {
        if (type === "container") imagePicked = false;
        return structuredClone(DEFAULTS[type]);
    }
    let draftDriven = $state(false);
    let jsonPreviewOpen = $derived(showJsonPreview);
    // A row a run would fail on (an env var without a name, port 0): the page
    // refuses to save it, and this says why next to the rows.
    const problem = $derived(readonly ? null : scriptProblem(value ?? ""));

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
            draft = fresh(untrack(() => defaultType));
            return;
        }

        const result = parseExecution(text);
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
            imagePicked = !isDefaultDraft();
        });
    });

    // Container and shell are one "Script" kind: the same script, run in a
    // container or without one. Compose can't be created in Station; it is
    // offered only to show and override a task a runwisp.toml [compose.*]
    // block synced up.
    type Kind = "script" | "http" | "compose";
    type Choice = { id: string; label: string; icon: Component };
    const kind = $derived<Kind>(
        draft.type === "container" || draft.type === "shell" ? "script" : draft.type,
    );
    const KINDS = $derived<Choice[]>([
        { id: "script", label: "Script", icon: Terminal },
        { id: "http", label: "HTTP", icon: Globe },
        ...(kind === "compose" ? [{ id: "compose", label: "Compose", icon: Layers }] : []),
    ]);
    const RUNS_IN: Choice[] = [
        { id: "container", label: "Container", icon: Container },
        { id: "shell", label: "Without a container", icon: Terminal },
    ];
    const READONLY_REASON = "You can view this task but not edit it.";
    // Why a type can't be picked, or undefined when it can. Read-only shows
    // the current type and locks the rest.
    function unavailableReason(type: TaskExecutionType): string | undefined {
        if (type === draft.type) return undefined;
        const entry = executionAvailability[type];
        if (entry?.disabled) return entry.reason || "This runner can't run it.";
        if (readonly) return READONLY_REASON;
        return undefined;
    }
    function kindReason(k: Kind): string | undefined {
        if (k === kind) return undefined;
        // A script can always run without a container.
        if (k === "script") return readonly ? READONLY_REASON : undefined;
        return unavailableReason(k);
    }
    // The greyed-out choice the user clicked; the dialog says why it's off,
    // and how to fix it when the runner is what refuses it.
    let explained = $state<{ label: string; reason: string; runner: boolean } | null>(null);
    function explain(c: Choice, reason: string) {
        const runner = !!executionAvailability[c.id as TaskExecutionType]?.disabled;
        explained = { label: c.label, reason, runner };
    }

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

    function setKind(c: Choice) {
        const next = c.id as Kind;
        if (next === kind) return;
        const reason = kindReason(next);
        if (reason) return explain(c, reason);
        confirmDiscard(() => {
            draftDriven = true;
            stash = {};
            draft = fresh(next === "script" ? defaultType : next);
        });
    }

    function setRunsIn(c: Choice) {
        const next = c.id as "container" | "shell";
        if (next === draft.type || kind !== "script") return;
        const reason = unavailableReason(next);
        if (reason) return explain(c, reason);
        const script = (draft as { script: string }).script;
        stash[draft.type as "container" | "shell"] = draft;
        draftDriven = true;
        draft = {
            ...(stash[next] ?? fresh(next)),
            script,
        } as TaskExecutionSchema;
    }

    function resetToDefault() {
        confirmDiscard(() => {
            parseError = null;
            draftDriven = true;
            stash = {};
            draft = fresh(defaultType);
        });
    }

    // Picking another runner moves an untouched draft to that runner's default:
    // off a backend it can't run, and onto a container once it can run one
    // (New task preselects the first online runner, which may lack Docker).
    // Only on a change, so opening a saved shell task never flips it.
    let lastDefault = untrack(() => defaultType);
    $effect(() => {
        const type = defaultType;
        const changed = type !== lastDefault;
        lastDefault = type;
        const current = untrack(() => draft.type);
        const disabled = !!executionAvailability[current]?.disabled;
        const rescript =
            changed && current !== type && (current === "container" || current === "shell");
        if (readonly || !(disabled || rescript)) return;
        if (!untrack(isDefaultDraft)) return;
        draftDriven = true;
        draft = fresh(type);
    });
</script>

<div class="space-y-4 {className}">
    <div class="flex items-center justify-between gap-3">
        <div class="text-on-surface-muted text-sm">
            Define how this task runs.{recommendContainer
                ? " Running scripts in a container is recommended."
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
        <!-- The real script, never the default in its place: saving that
             would silently replace the task's script. -->
        <CodeEditor bind:value language="json" {readonly} rows={16} />
    {:else}
        <div class="bg-surface-raised shadow-card rounded-[3px] p-4">
            <!-- Not the shared Tabs: a greyed-out choice here stays hoverable and
             clickable, so it can say why it's off (tooltip, then a dialog). -->
            {#snippet choices(
                label: string,
                items: Choice[],
                current: string,
                reasonOf: (id: string) => string | undefined,
                pick: (c: Choice) => void,
            )}
                <div
                    class="border-outline bg-surface-sunken flex flex-wrap gap-1 rounded-[3px] border p-1"
                    role="radiogroup"
                    aria-label={label}
                >
                    {#each items as c (c.id)}
                        {@const Icon = c.icon}
                        {@const active = current === c.id}
                        {@const reason = reasonOf(c.id)}
                        {#snippet choiceButton()}
                            <button
                                type="button"
                                role="radio"
                                aria-checked={active}
                                aria-disabled={reason ? true : undefined}
                                class={[
                                    "inline-flex items-center justify-center gap-2 rounded-[3px] px-4 py-2.5 font-mono text-sm",
                                    active
                                        ? "text-primary-soft-text bevel-primary"
                                        : "text-on-surface-muted",
                                    reason
                                        ? "cursor-help opacity-50"
                                        : !active && "hover:text-primary",
                                ]}
                                onclick={() => pick(c)}
                            >
                                <Icon
                                    size={16}
                                    class={active ? "text-primary" : "text-on-surface-faint"}
                                />
                                <span>{c.label}</span>
                            </button>
                        {/snippet}
                        {#if reason}
                            <Tooltip content={reason} wide>{@render choiceButton()}</Tooltip>
                        {:else}
                            {@render choiceButton()}
                        {/if}
                    {/each}
                </div>
            {/snippet}

            {@render choices(
                "Execution type",
                KINDS,
                kind,
                (id) => kindReason(id as Kind),
                setKind,
            )}

            {#if kind === "script"}
                <div class="mt-3 flex flex-wrap items-center gap-3">
                    <span class="text-on-surface-muted text-sm">Runs in</span>
                    {@render choices(
                        "Runs in",
                        RUNS_IN,
                        draft.type,
                        (id) => unavailableReason(id as TaskExecutionType),
                        setRunsIn,
                    )}
                </div>
            {/if}

            {#if disabledReason}
                <div
                    class="text-warning-soft-text bevel-warning-soft-text mt-3 rounded-[3px] border border-transparent px-3 py-2 text-sm"
                >
                    {disabledReason}
                </div>
            {/if}

            <div class="mt-4">
                {#if draft.type === "container"}
                    <ExecutionContainerComponent
                        bind:execution={draft}
                        bind:imagePicked
                        {readonly}
                    />
                {:else if draft.type === "shell"}
                    <ExecutionShell bind:execution={draft} {readonly} />
                {:else if draft.type === "http"}
                    <ExecutionHttp bind:execution={draft} {readonly} {variableNames} />
                {:else if draft.type === "compose"}
                    <ExecutionCompose bind:execution={draft} {readonly} />
                {/if}
            </div>

            {#if problem}
                <div
                    class="text-danger-soft-text bevel-danger-soft-text mt-4 rounded-[3px] border border-transparent px-3 py-2 text-sm"
                    role="alert"
                >
                    Can't save yet. {problem}
                </div>
            {/if}
        </div>
    {/if}

    {#if jsonPreviewOpen}
        <div class="space-y-2">
            <div class="flex items-center justify-between gap-3">
                <div class="text-on-surface text-sm font-medium">Output JSON</div>
                <button
                    type="button"
                    class="bevel-neutral text-on-surface hover:bevel-primary hover:text-primary rounded-[3px] px-2 py-1 text-xs font-medium"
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
        <p>{explained?.reason}</p>
        {#if explained?.runner}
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
