<!--
  A freshly minted token, shown whole: wrapped monospace instead of a
  one-line input that cuts it off without an ellipsis.
-->
<script lang="ts">
    import { CopyFeedback } from "@runwisp/ui";

    let { token }: { token: string } = $props();

    const copy = new CopyFeedback();
</script>

<div class="flex items-start gap-2">
    <code
        class="border-outline bg-surface text-on-surface min-w-0 flex-1 rounded-[3px] border px-3 py-2 font-mono text-xs break-all select-all"
        >{token}</code
    >
    <!-- Same text button as CodeBlock's (surface variant) copy. -->
    <button
        type="button"
        onclick={() => copy.copy(token)}
        class="border-outline bg-surface-raised text-on-surface-faint hover:border-outline-hover hover:text-primary mt-[3px] inline-flex shrink-0 items-center rounded-[3px] border px-2 py-1 font-mono text-xs"
        aria-label={copy.copied ? "Copied" : "Copy token"}
    >
        {copy.copied ? "[copied]" : "[copy]"}
    </button>
</div>
