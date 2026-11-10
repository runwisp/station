<script lang="ts">
    import { Input, Select } from "@runwisp/ui";

    // A number plus a unit select over one base value (bytes, milliseconds…).
    // `units` are multipliers of the base, smallest first.
    let {
        value = $bindable(),
        units,
        defaultUnit,
        label,
        hint,
        placeholder,
    } = $props<{
        /** Value in base units; null means unset. */
        value?: number | null;
        units: { value: number; label: string }[];
        /** Unit preselected while the value is unset. */
        defaultUnit: number;
        label?: string;
        hint?: string;
        placeholder?: string;
    }>();

    const id = $props.id();
    let amount = $state<number | null>(null);
    // svelte-ignore state_referenced_locally
    let unit = $state(defaultUnit);

    // Re-split when the byte value changes from outside (load, reset);
    // our own writes already match, so they don't bounce the unit around.
    $effect(() => {
        if (value == null) {
            if (amount != null) amount = null;
            return;
        }
        if (amount != null && amount * unit === value) return;
        const fit = units.findLast((u: { value: number }) => value % u.value === 0) ?? units[0]!;
        unit = fit.value;
        amount = value / fit.value;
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

<div class="space-y-1.5">
    {#if label}
        <label for={id} class="text-on-surface-muted block font-mono text-xs font-medium">
            {label}
        </label>
    {/if}
    <div class="flex gap-2">
        <Input
            {id}
            type="number"
            min="0"
            class="min-w-0 flex-1"
            value={amount}
            oninput={onAmount}
            {placeholder}
        />
        <!-- Select's root is w-full; the wrapper sets its width. -->
        <div class="w-24 shrink-0">
            <Select value={unit} options={units} onchange={onUnit} />
        </div>
    </div>
    {#if hint}
        <p class="text-on-surface-muted font-sans text-xs">{hint}</p>
    {/if}
</div>
