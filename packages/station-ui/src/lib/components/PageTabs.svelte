<!--
  A page's section tabs (task, runner, notification settings): a frosted bar
  like the page header, with the active tab pressed into it as a white well.
  Not @runwisp/ui's Tabs, whose hairline underline predates the frost look.
  Phones drop the icons and scroll the bar, fading its right edge.
-->
<script lang="ts">
    import type { Component, Snippet } from "svelte";

    interface Tab {
        id: string;
        label: string;
        icon?: Component;
        badge?: string | number;
        dirty?: boolean;
        disabled?: boolean;
    }

    interface Props {
        tabs: Tab[];
        activeTab?: string;
        onChange?: (tabId: string) => void;
        children?: Snippet<[string]>;
        class?: string;
    }

    let {
        tabs,
        activeTab = $bindable(),
        onChange,
        children,
        class: className = "",
    }: Props = $props();

    const current = $derived(activeTab ?? tabs[0]?.id ?? "");

    let bar = $state<HTMLElement>();

    // On phones the bar scrolls: keep the active tab clear of the right fade.
    $effect(() => {
        const el = bar?.querySelector<HTMLElement>(`[data-tab="${CSS.escape(current)}"]`);
        if (!bar || !el) return;
        const fade = 32;
        const left = el.offsetLeft;
        const right = left + el.offsetWidth;
        if (left < bar.scrollLeft) bar.scrollLeft = left;
        else if (right > bar.scrollLeft + bar.clientWidth - fade)
            bar.scrollLeft = right - bar.clientWidth + fade;
    });

    function select(tab: Tab) {
        if (tab.disabled) return;
        activeTab = tab.id;
        onChange?.(tab.id);
    }
</script>

<div class={className}>
    <div
        bind:this={bar}
        class="frost frost-raised shadow-card-edge [scrollbar-width:none] overflow-x-auto rounded-[3px] max-sm:[mask-image:linear-gradient(to_right,black_calc(100%_-_2rem),transparent)]"
    >
        <div class="flex w-max min-w-full gap-1 p-1 max-sm:pr-8" role="tablist">
            {#each tabs as tab (tab.id)}
                {@const active = current === tab.id}
                <button
                    type="button"
                    id="tab-{tab.id}"
                    data-tab={tab.id}
                    role="tab"
                    aria-selected={active}
                    aria-controls="tabpanel-{tab.id}"
                    disabled={tab.disabled}
                    class="group inline-flex cursor-pointer items-center gap-2 rounded-[3px] px-3.5 py-2 font-mono text-sm font-medium whitespace-nowrap transition-colors disabled:cursor-not-allowed disabled:opacity-50 max-sm:px-3 {active
                        ? 'well text-on-surface'
                        : 'text-on-surface-muted hover:text-on-surface glass-hover'}"
                    onclick={() => select(tab)}
                >
                    {#if tab.icon}
                        {@const Icon = tab.icon}
                        <Icon
                            size={16}
                            class="max-sm:hidden {active
                                ? 'text-primary'
                                : 'text-on-surface-faint group-hover:text-on-surface-muted'}"
                        />
                    {/if}
                    <span>{tab.label}</span>
                    {#if tab.dirty}
                        <span
                            class="h-1.5 w-1.5 rounded-full {active
                                ? 'bg-warning-surface'
                                : 'bg-on-surface-faint'}"
                            aria-label="Unsaved changes"
                            title="Unsaved changes"
                        ></span>
                    {/if}
                    {#if tab.badge || tab.badge === 0}
                        <span
                            class="rounded-[3px] px-1.5 py-0.5 font-mono text-xs {active
                                ? 'bg-primary-soft text-primary-soft-text'
                                : 'bg-surface-sunken text-on-surface-muted'}"
                        >
                            {tab.badge}
                        </span>
                    {/if}
                </button>
            {/each}
        </div>
    </div>

    {#if children && current}
        <div id="tabpanel-{current}" role="tabpanel" aria-labelledby="tab-{current}" class="mt-4">
            {@render children(current)}
        </div>
    {/if}
</div>

<style>
    /* The active tab, pressed into the frost: the card's white (the page's
       deepest tone in dark), a soft inner shadow and a white lower lip. */
    .well {
        background: var(--rw-surface-raised);
        box-shadow:
            inset 0 1px 2px color-mix(in oklab, var(--rw-on-surface) 10%, transparent),
            inset 0 0 0 1px color-mix(in oklab, var(--rw-on-surface) 6%, transparent),
            0 1px 0 rgb(255 255 255 / 0.95);
    }
    :global(.dark) .well {
        background: var(--rw-surface-sunken);
        box-shadow:
            inset 0 1px 2px rgb(0 0 0 / 0.5),
            inset 0 0 0 1px rgb(255 255 255 / 0.03),
            0 1px 0 rgb(255 255 255 / 0.05);
    }
    /* Hover: the glass gets a touch whiter. */
    .glass-hover:hover:not(:disabled) {
        background: color-mix(in oklab, var(--rw-surface-raised) 55%, transparent);
    }
    :global(.dark) .glass-hover:hover:not(:disabled) {
        background: rgb(255 255 255 / 0.035);
    }
</style>
