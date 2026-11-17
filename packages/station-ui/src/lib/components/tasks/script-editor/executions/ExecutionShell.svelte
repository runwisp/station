<script lang="ts">
    import { Container, Info } from "@lucide/svelte";
    import CodeEditor from "../CodeEditor.svelte";
    import { Input } from "@runwisp/ui";
    import type { TaskShellExecution } from "../../task-script-schema.js";

    interface Props {
        execution: TaskShellExecution;
        readonly?: boolean;
        /** Offered only when the runner can run containers. */
        onSwitchToContainer?: () => void;
    }

    let { execution = $bindable(), readonly = false, onSwitchToContainer }: Props = $props();

    const shellScriptPlaceholder = '#!/bin/sh\nset -eu\n\necho "Hello from RunWisp"';
</script>

<div class="space-y-4">
    <p class="text-on-surface-muted flex flex-wrap items-center gap-x-2 text-sm">
        <Info size={14} class="shrink-0" />
        Runs directly on the runner's host as the daemon's user, without isolation.
        {#if onSwitchToContainer && !readonly}
            <button
                type="button"
                class="text-primary inline-flex items-center gap-1 font-medium hover:underline"
                onclick={onSwitchToContainer}
            >
                <Container size={14} /> Switch to container
            </button>
        {/if}
    </p>

    <CodeEditor
        bind:value={execution.script}
        language="shell"
        label="Shell script"
        {readonly}
        rows={14}
        placeholder={shellScriptPlaceholder}
    />

    <div class="grid grid-cols-1 gap-4 md:grid-cols-3">
        <Input
            label="Shell"
            placeholder="/bin/sh"
            value={execution.shell ?? ""}
            disabled={readonly}
            class="font-mono"
            hint="Interpreter (absolute path). Empty uses the daemon default."
            oninput={(e) => (execution.shell = e.currentTarget.value || undefined)}
        />
        <Input
            label="Working directory"
            placeholder="(daemon default)"
            value={execution.workingDir ?? ""}
            disabled={readonly}
            class="font-mono"
            hint="Process working directory. Empty inherits the daemon's."
            oninput={(e) => (execution.workingDir = e.currentTarget.value || undefined)}
        />
        <Input
            label="Umask"
            placeholder="0022"
            value={execution.umask ?? ""}
            disabled={readonly}
            class="font-mono"
            hint="Octal file-creation mask. Empty inherits the daemon's."
            oninput={(e) => (execution.umask = e.currentTarget.value || undefined)}
        />
    </div>
</div>
