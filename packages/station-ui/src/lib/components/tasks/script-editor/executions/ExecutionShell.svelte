<script lang="ts">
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
            oninput={(e) => (execution.shell = e.currentTarget.value || undefined)}
        />
        <Input
            label="Working directory"
            placeholder="(daemon default)"
            value={execution.workingDir ?? ""}
            disabled={readonly}
            class="font-mono"
            oninput={(e) => (execution.workingDir = e.currentTarget.value || undefined)}
        />
        <Input
            label="Umask"
            placeholder="0022"
            value={execution.umask ?? ""}
            disabled={readonly}
            class="font-mono"
            oninput={(e) => (execution.umask = e.currentTarget.value || undefined)}
        />
    </div>
</div>
