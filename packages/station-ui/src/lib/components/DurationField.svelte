<!-- The one way to enter a duration: a number and its unit. -->
<script lang="ts">
    import { DURATION_UNITS, type DurationUnit } from "../utils/units.js";
    import UnitInput from "./UnitInput.svelte";

    interface Props {
        /** Milliseconds; null means unset. */
        value?: number | null;
        /** Units offered, smallest first. */
        units?: DurationUnit[];
        /** Unit preselected while the value is unset; the smallest by default. */
        defaultUnit?: DurationUnit;
        label: string;
        placeholder?: string;
        error?: string;
        hint?: string;
        disabled?: boolean;
    }

    let {
        value = $bindable(),
        units = ["seconds", "minutes", "hours", "days"],
        defaultUnit = units[0]!,
        ...rest
    }: Props = $props();

    const options = $derived(units.map((u) => ({ value: DURATION_UNITS[u], label: u })));
</script>

<UnitInput bind:value units={options} defaultUnit={DURATION_UNITS[defaultUnit]} {...rest} />
