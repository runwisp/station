<!--
  The script of a runwisp.toml task that runs its TOML's command: read-only,
  as the runner resolved it, with an Override that hands an editable copy to
  the script editor. Reset the override to come back here.
-->
<script lang="ts">
    import { FileCode, Pencil } from "@lucide/svelte";
    import { Button } from "@runwisp/ui";
    import CodeEditor from "./script-editor/CodeEditor.svelte";
    import { taskExecutionSchema, type TaskExecution } from "./task-script-schema.js";

    interface Props {
        runnerId: string;
        /** TaskDTO.resolvedScript: the command the runner resolved from its TOML. */
        resolved?: unknown;
        readonly?: boolean;
        onOverride: (execution: TaskExecution) => void;
    }

    let { runnerId, resolved = null, readonly = false, onOverride }: Props = $props();

    // What the runner reported; null when it reported nothing.
    const reported = $derived.by((): unknown => {
        if (typeof resolved !== "string") return resolved ?? null;
        try {
            return JSON.parse(resolved);
        } catch {
            return null;
        }
    });
    // null when the report doesn't fit the editor (say, a field newer than this
    // dashboard): it's still shown, just not offered as an override.
    const execution = $derived.by(() => {
        const parsed = taskExecutionSchema.safeParse(reported);
        return parsed.success ? parsed.data : null;
    });
    // A shell task is its script: show that, not the JSON wrapped around it.
    const shell = $derived(execution?.type === "shell" && execution.script ? execution : null);
</script>

<div class="border-outline bg-surface-raised space-y-4 rounded-[3px] border p-4 shadow-sm">
    <div class="flex flex-wrap items-start justify-between gap-3">
        <div class="flex items-start gap-3">
            <FileCode size={18} class="text-on-surface-faint mt-0.5 shrink-0" />
            <div>
                <div class="text-on-surface text-sm font-semibold">
                    Defined in <code class="font-mono">runwisp.toml</code> on
                    <span class="font-mono">{runnerId}</span>
                </div>
                <div class="text-on-surface-muted mt-0.5 max-w-prose text-sm">
                    The runner runs the command its runwisp.toml defines, and picks up changes to
                    it. Override it to run something else from Station; you can reset it to the TOML
                    later.
                </div>
            </div>
        </div>
        {#if !readonly}
            <Button
                variant="secondary"
                onclick={() => execution && onOverride(structuredClone(execution))}
                disabled={!execution}
            >
                {#snippet icon()}<Pencil size={16} />{/snippet}
                Override in Station
            </Button>
        {/if}
    </div>

    {#if shell}
        <CodeEditor
            value={shell.script}
            language="shell"
            readonly
            rows={10}
            label="Command"
            hint={`Runs via ${shell.shell || "the daemon's default shell"}${shell.workingDir ? ` in ${shell.workingDir}` : ""}.`}
        />
    {:else if reported}
        <CodeEditor
            value={JSON.stringify(execution ?? reported, null, 2)}
            language="json"
            readonly
            rows={10}
            label="Command reported by the runner"
            hint={execution
                ? undefined
                : "This dashboard can't edit this command, so it can't be overridden here."}
        />
    {:else}
        <div
            class="border-outline bg-surface text-on-surface-muted rounded-[3px] border px-3 py-2 text-sm"
        >
            The runner hasn't reported this command yet.
        </div>
    {/if}
</div>
