<script lang="ts">
    import { Input, Select, Checkbox } from "@runwisp/ui";
    import { Layers } from "@lucide/svelte";
    import type { TaskComposeExecution } from "../../task-script-schema.js";

    interface Props {
        execution: TaskComposeExecution;
        readonly?: boolean;
    }

    let { execution = $bindable(), readonly = false }: Props = $props();

    // profiles / envFile are string arrays on the wire; the UI edits them as
    // comma-separated text and normalises back to arrays (empty → undefined so
    // the omitempty wire shape stays clean).
    const toList = (s: string): string[] | undefined => {
        const items = s
            .split(",")
            .map((v) => v.trim())
            .filter(Boolean);
        return items.length ? items : undefined;
    };

    let profilesText = $state((execution.profiles ?? []).join(", "));
    let envFileText = $state((execution.envFile ?? []).join(", "));

    const isStack = $derived(execution.mode === "stack");
</script>

<div class="space-y-6">
    <div
        class="text-info-soft-text bevel-info-soft-text flex items-center gap-2 rounded-[3px] border border-transparent px-3 py-2 text-sm"
    >
        <Layers size={16} class="shrink-0" />
        <span>
            Runs a service (or the whole project) from a docker compose file already present on the
            runner host. The runner shells out to <code>docker compose</code>.
        </span>
    </div>

    <div class="grid grid-cols-1 gap-4 md:grid-cols-2">
        <Input
            label="Compose file"
            placeholder="docker-compose.yml"
            bind:value={execution.file}
            disabled={readonly}
            class="font-mono"
            hint="Path to the compose file on the runner host."
        />
        <Input
            label="Project name"
            placeholder="my-project"
            bind:value={execution.projectName}
            disabled={readonly}
            class="font-mono"
        />
    </div>

    <div class="grid grid-cols-1 gap-4 md:grid-cols-2">
        <Select
            label="Mode"
            disabled={readonly}
            value={execution.mode}
            options={[
                { value: "run", label: "Single service" },
                { value: "stack", label: "Whole stack" },
                { value: "exec", label: "Command in a running service" },
            ]}
            onchange={(v) => (execution.mode = v as TaskComposeExecution["mode"])}
        />
        {#if !isStack}
            <Input
                label="Service"
                placeholder="web"
                value={execution.service ?? ""}
                disabled={readonly}
                class="font-mono"
                hint="The compose service to run."
                oninput={(e) => (execution.service = e.currentTarget.value || undefined)}
            />
        {/if}
    </div>

    {#if execution.mode === "exec"}
        <Input
            label="Command"
            placeholder="php artisan schedule:run"
            value={execution.command ?? ""}
            disabled={readonly}
            class="font-mono"
            hint="Runs with the service container's shell (docker compose exec)."
            oninput={(e) => (execution.command = e.currentTarget.value || undefined)}
        />
    {/if}

    <div class="grid grid-cols-1 gap-4 md:grid-cols-2">
        <Input
            label="Profiles"
            placeholder="prod, worker"
            value={profilesText}
            disabled={readonly}
            class="font-mono"
            hint="Comma-separated compose profiles to enable."
            oninput={(e) => {
                profilesText = e.currentTarget.value;
                execution.profiles = toList(profilesText);
            }}
        />
        <Input
            label="Env files"
            placeholder=".env, .env.prod"
            value={envFileText}
            disabled={readonly}
            class="font-mono"
            hint="Comma-separated --env-file paths."
            oninput={(e) => {
                envFileText = e.currentTarget.value;
                execution.envFile = toList(envFileText);
            }}
        />
    </div>

    <div class="grid grid-cols-1 gap-4 md:grid-cols-2">
        <Input
            label="Working directory"
            placeholder="(daemon default)"
            value={execution.workingDir ?? ""}
            disabled={readonly}
            class="font-mono"
            hint="Directory to run docker compose from."
            oninput={(e) => (execution.workingDir = e.currentTarget.value || undefined)}
        />
        <Select
            label="Pull policy"
            disabled={readonly}
            value={execution.pull ?? "missing"}
            options={[
                { value: "missing", label: "Missing (default)" },
                { value: "always", label: "Always" },
                { value: "never", label: "Never" },
            ]}
            onchange={(v) => (execution.pull = v as TaskComposeExecution["pull"])}
        />
    </div>

    <Checkbox
        label="Start dependencies (--with-deps)"
        checked={execution.withDeps ?? false}
        disabled={readonly}
        onchange={(e) => (execution.withDeps = e.currentTarget.checked || undefined)}
    />
</div>
