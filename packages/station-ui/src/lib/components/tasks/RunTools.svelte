<!-- The console's tools on the run line: find, wrap, download. -->
<script lang="ts">
    import { Download, Search, TextWrap } from "@lucide/svelte";

    interface Props {
        /** The console is showing, so find and wrap apply. */
        console: boolean;
        onToggleFind?: () => void;
        findOpen?: boolean;
        wrap: boolean;
        onDownload?: () => void;
    }

    let {
        console: showing,
        onToggleFind,
        findOpen = false,
        wrap = $bindable(),
        onDownload,
    }: Props = $props();

    const tool = (on: boolean) =>
        `cursor-pointer rounded-[3px] p-1.5 active:translate-y-px ${on ? "bevel-primary text-primary" : "text-on-surface-muted hover:bevel-neutral hover:text-on-surface"}`;
</script>

{#if showing}
    {#if onToggleFind}
        <button
            type="button"
            class={tool(findOpen)}
            title="Find in log (/)"
            aria-label="Find in log"
            aria-pressed={findOpen}
            onclick={onToggleFind}
        >
            <Search size={15} />
        </button>
    {/if}
    <button
        type="button"
        class={tool(wrap)}
        title={wrap ? "Unwrap lines" : "Wrap long lines"}
        aria-label="Wrap long lines"
        aria-pressed={wrap}
        onclick={() => (wrap = !wrap)}
    >
        <TextWrap size={15} />
    </button>
{/if}
{#if onDownload}
    <button
        type="button"
        class={tool(false)}
        title="Download log"
        aria-label="Download log"
        onclick={onDownload}
    >
        <Download size={15} />
    </button>
{/if}
