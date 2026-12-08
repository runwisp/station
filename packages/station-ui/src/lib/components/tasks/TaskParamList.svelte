<!-- The task's parameters, read-only: they are declared in runwisp.toml. -->
<script lang="ts">
    import { Variable } from "@lucide/svelte";
    import { Card } from "@runwisp/ui";
    import { paramDefaults, taskParams } from "./params.js";
    import type { Task } from "./types.js";

    let { task }: { task: Task } = $props();

    const params = $derived(taskParams(task));
    const defaults = $derived(paramDefaults(task));
</script>

{#if params.length > 0}
    <section class="mt-8 max-w-4xl space-y-4">
        <h3
            class="text-on-surface-muted flex items-center gap-2 text-sm font-semibold tracking-wider uppercase"
        >
            <Variable size={16} /> Parameters
        </h3>
        <Card padding="none">
            <dl class="divide-outline m-0 divide-y">
                {#each params as [name, p] (name)}
                    <div class="flex gap-4 px-4 py-2.5 text-sm">
                        <dt class="text-on-surface w-40 shrink-0 truncate font-mono" title={name}>
                            {name}{#if p.required}<span class="text-danger-soft-text"> *</span>{/if}
                        </dt>
                        <dd class="text-on-surface-muted m-0 min-w-0 flex-1 space-y-0.5">
                            <div class="font-mono break-all">
                                {defaults[name] || "(empty)"}
                                {#if p.choices?.length}
                                    <span class="text-on-surface-faint">
                                        · {p.allowCustom ? "e.g." : "one of"}
                                        {p.choices.join(", ")}
                                    </span>
                                {/if}
                            </div>
                            {#if p.description}<div class="text-xs">{p.description}</div>{/if}
                        </dd>
                    </div>
                {/each}
            </dl>
        </Card>
    </section>
{/if}
