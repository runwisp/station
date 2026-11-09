<script lang="ts">
    import { Select } from "@runwisp/ui";
    import type { SelectOption } from "@runwisp/ui/components/Select.svelte";

    // The org-wide run table's task and runner pickers. Each searches on the
    // station (option values are ids); only the newest answer lands.
    let {
        taskFilter = $bindable(),
        runnerFilter = $bindable(),
        searchTasks,
        searchRunners,
    }: {
        taskFilter: string;
        runnerFilter: string;
        searchTasks: (query: string) => Promise<SelectOption[]>;
        searchRunners: (query: string) => Promise<SelectOption[]>;
    } = $props();

    let taskOptions = $state<SelectOption[]>([]);
    let runnerOptions = $state<SelectOption[]>([]);
    let searchSeq = { task: 0, runner: 0 };
    async function search(kind: "task" | "runner", q: string) {
        const seq = ++searchSeq[kind];
        const found = await (kind === "task" ? searchTasks(q) : searchRunners(q));
        if (seq !== searchSeq[kind]) return;
        const all = { value: "", label: kind === "task" ? "All tasks" : "All runners" };
        // Keep the picked option listed so the trigger still shows its label.
        const picked = kind === "task" ? taskFilter : runnerFilter;
        const prev = (kind === "task" ? taskOptions : runnerOptions).find(
            (o) => o.value === picked,
        );
        const kept =
            picked && !found.some((o) => o.value === picked)
                ? [prev ?? { value: picked, label: picked }]
                : [];
        const next = [all, ...kept, ...found];
        if (kind === "task") taskOptions = next;
        else runnerOptions = next;
    }
</script>

<div class="w-56">
    <Select
        bind:value={taskFilter}
        options={taskOptions}
        searchable
        onsearch={(q) => search("task", q)}
        placeholder="All tasks"
    />
</div>
<div class="w-44">
    <Select
        bind:value={runnerFilter}
        options={runnerOptions}
        searchable
        onsearch={(q) => search("runner", q)}
        placeholder="All runners"
    />
</div>
