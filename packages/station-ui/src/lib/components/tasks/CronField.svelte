<!-- CronInput, for the expressions its own preview can't read (@every 1h30m, 5#L)
     and calls invalid: those get their explanation here instead. -->
<script lang="ts">
    import { CronInput } from "@runwisp/ui";
    import { getExplanation } from "./schedule-format.js";

    let { value = $bindable(), timezone }: { value: string; timezone?: string } = $props();

    const own = $derived(/^\s*@every\b|#L/i.test(value));
    const explanation = $derived(getExplanation(value));
    const invalid = $derived(explanation === "Invalid schedule");
</script>

<!-- CronInput's preview is the last block of its root. -->
<div class="space-y-2 {own ? '[&>div:first-child>div:last-child]:hidden' : ''}">
    <CronInput bind:value {timezone} />
    {#if own}
        <p
            class="rounded-[3px] p-3 text-sm font-medium {invalid
                ? 'bevel-danger-soft-text text-danger-soft-text'
                : 'bevel-neutral text-on-surface'}"
        >
            {explanation}
        </p>
    {/if}
</div>
