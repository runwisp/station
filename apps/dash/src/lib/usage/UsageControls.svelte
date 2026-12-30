<!-- The metric and range of a Resources view. -->
<script lang="ts">
    import { ChoiceGroup } from "@runwisp/ui";
    import { METRICS, RANGES } from "./usage.js";
    import { usageView } from "./usage-data.svelte.js";
</script>

<div class="mb-4 -ml-2 flex flex-wrap justify-between gap-1">
    <ChoiceGroup
        label="Measure"
        options={METRICS}
        value={usageView.metric}
        onselect={(m) => (usageView.metric = m)}
    />
    <ChoiceGroup
        label="Time range"
        options={RANGES}
        value={usageView.hours}
        onselect={(h) => (usageView.hours = h)}
    />
</div>
