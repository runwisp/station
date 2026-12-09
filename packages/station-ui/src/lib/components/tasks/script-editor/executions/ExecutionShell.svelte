<script lang="ts">
    import { Info } from "@lucide/svelte";
    import CodeEditor from "../CodeEditor.svelte";
    import { Input } from "@runwisp/ui";
    import type { TaskShellExecution } from "../../task-script-schema.js";

    interface Props {
        execution: TaskShellExecution;
        readonly?: boolean;
    }

    let { execution = $bindable(), readonly = false }: Props = $props();

    const shellScriptPlaceholder = '#!/bin/sh\nset -eu\n\necho "Hello from RunWisp"';
</script>

<div class="space-y-4">
    <p class="text-on-surface-muted flex items-start gap-x-2 text-sm">
        <Info size={14} class="shrink-0" />
        Runs as the daemon's user, without isolation: on the machine itself with the binary install, inside
        the daemon's container with the Docker install.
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
