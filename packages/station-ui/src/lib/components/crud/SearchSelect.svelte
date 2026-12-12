<script lang="ts">
    import { untrack } from "svelte";
    import { Select } from "@runwisp/ui";
    import type { SelectOption } from "@runwisp/ui/components/Select.svelte";

    // A list filter's picker that searches on the station (option values are
    // ids, such as a task's or a runner's). Only the newest answer lands, and
    // the picked option stays listed so the trigger keeps showing it.
    let {
        value = $bindable(),
        search,
        all,
    }: {
        value: string;
        search: (query: string) => Promise<SelectOption[]>;
        /** The option that clears the filter, also the placeholder: "All runners". */
        all: string;
    } = $props();

    let options = $state<SelectOption[]>(untrack(() => (value ? [{ value, label: value }] : [])));
    let seq = 0;
    async function onsearch(q: string) {
        const mine = ++seq;
        const found = await search(q);
        if (mine !== seq) return;
        const prev = options.find((o) => o.value === value);
        const kept =
            value && !found.some((o) => o.value === value) ? [prev ?? { value, label: value }] : [];
        options = [{ value: "", label: all }, ...kept, ...found];
    }
</script>

<Select bind:value {options} searchable {onsearch} placeholder={all} />
