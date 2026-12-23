<!--
  The end of a form page: its main button and, while it's blocked, why. Pinned
  to the window's bottom until the form's end is reached, so it's always in reach.
-->
<script lang="ts">
    import { Button } from "@runwisp/ui";

    let {
        label,
        onclick,
        loading = false,
        disabled = false,
        reason = "",
        class: className = "",
    }: {
        label: string;
        onclick: () => void;
        loading?: boolean;
        /** Blocked for something the form itself already says. */
        disabled?: boolean;
        /** Why it's blocked, shown beside the button. */
        reason?: string;
        class?: string;
    } = $props();
</script>

<div
    class="frost frost-raised shadow-float sticky bottom-4 z-30 flex flex-wrap items-center justify-end gap-x-4 gap-y-2 rounded-[3px] border px-4 py-3 text-sm {className}"
>
    {#if reason}<span class="text-on-surface-muted">{reason}</span>{/if}
    <Button size="sm" variant="primary" {loading} disabled={disabled || !!reason} {onclick}>
        {label}
    </Button>
</div>
