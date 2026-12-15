<!-- One choice of a few, as a row of cards. Native radios (sr-only) give the
     arrow keys and the checked state; the card shows focus and one active
     style. Not @runwisp/ui's RadioGroup: it always shows its label as a
     legend, and most of these sit under a section heading that names them. -->
<script lang="ts" generics="T extends string">
    let {
        value = $bindable(),
        options,
        label,
        showLabel = false,
        hint,
        disabled = false,
    }: {
        value: T;
        options: readonly { value: T; label: string }[];
        /** Names the group; shown only with showLabel (a heading usually names it). */
        label: string;
        showLabel?: boolean;
        /** Under the cards: why they're locked. */
        hint?: string;
        disabled?: boolean;
    } = $props();

    const name = $props.id();
</script>

<fieldset class="min-w-0 space-y-1.5">
    <legend
        class={showLabel ? "text-on-surface-muted mb-1.5 font-mono text-xs font-medium" : "sr-only"}
    >
        {label}
    </legend>
    <div class="flex flex-col gap-3 sm:flex-row">
        {#each options as option (option.value)}
            <label
                class="border-outline bg-surface-raised text-on-surface has-checked:bevel-primary has-checked:text-primary-soft-text has-focus-visible:ring-ring has-enabled:hover:border-primary flex-1 cursor-pointer rounded-[3px] border px-4 py-3 text-sm font-medium has-checked:border-transparent has-focus-visible:ring-2 has-disabled:cursor-not-allowed has-[:disabled:not(:checked)]:opacity-50"
            >
                <input
                    type="radio"
                    class="sr-only"
                    {name}
                    value={option.value}
                    {disabled}
                    bind:group={value}
                />
                {option.label}
            </label>
        {/each}
    </div>
    {#if hint}
        <p class="text-on-surface-muted text-xs">{hint}</p>
    {/if}
</fieldset>
