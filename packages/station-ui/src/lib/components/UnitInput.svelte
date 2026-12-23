<!-- A number and its unit, over one base value (bytes, milliseconds…). For a
     duration use DurationField. -->
<script lang="ts">
    import { Input, Select } from "@runwisp/ui";
    import { fitUnit, type Unit } from "../utils/units.js";

    interface Props {
        /** Value in base units; null means unset. */
        value?: number | null;
        /** Smallest first. */
        units: Unit[];
        /** Unit preselected while the value is unset. */
        defaultUnit: number;
        label: string;
        placeholder?: string;
        error?: string;
        hint?: string;
        disabled?: boolean;
    }

    let {
        value = $bindable(),
        units,
        defaultUnit,
        label,
        placeholder,
        error,
        hint,
        disabled = false,
    }: Props = $props();

    const id = $props.id();
    let amount = $state<number | null>(null);
    // svelte-ignore state_referenced_locally
    let unit = $state(defaultUnit);

    // Re-split when the value changes from outside (load, reset); our own
    // writes already match, so they don't bounce the unit around.
    $effect.pre(() => {
        if (value == null) {
            if (amount != null) amount = null;
            return;
        }
        if (amount != null && Math.round(amount * unit) === value) return;
        unit = fitUnit(value, units, unit);
        amount = value / unit;
    });

    // Read from the event, not the bindings: bind:value and oninput order
    // isn't guaranteed, so `amount` may still hold the previous keystroke.
    function onAmount(e: Event & { currentTarget: HTMLInputElement }) {
        const n = e.currentTarget.valueAsNumber;
        amount = Number.isNaN(n) ? null : n;
        value = amount == null ? null : Math.round(amount * unit);
    }

    function onUnit(next: unknown) {
        unit = next as number;
        if (amount != null) value = Math.round(amount * unit);
    }
</script>

<div class="space-y-1.5" role="group" aria-label={label}>
    <label for={id} class="text-on-surface-muted block font-mono text-xs font-medium">
        {label}
    </label>
    <div class="flex gap-2">
        <!-- The error is the caller's to clear: Input would drop it on the next
             keystroke, valid or not. step: 1.5 hours is fine. The number sits
             against its unit, so the browser's spin buttons, which would keep a
             gap there, are off. -->
        <Input
            {id}
            type="number"
            min="0"
            step="any"
            class="min-w-0 flex-1 [&_input]:[appearance:textfield] [&_input]:text-right [&_input::-webkit-inner-spin-button]:appearance-none"
            value={amount}
            oninput={onAmount}
            bind:error={() => error, () => {}}
            {hint}
            {placeholder}
            {disabled}
        />
        <!-- Select's root is w-full; the wrapper sets its width. -->
        <div class="w-32 shrink-0">
            <Select value={unit} options={units} onchange={onUnit} {disabled} />
        </div>
    </div>
</div>
