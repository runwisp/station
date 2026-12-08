<script lang="ts">
    import { tick } from "svelte";
    import { ChevronsUpDown, Check, BuildingComplex, Plus } from "@lucide/svelte";

    type Organization = {
        id: string;
        name: string;
        logoUrl?: string;
    };

    interface Props {
        organizations: readonly Organization[] | Organization[];
        selectedId: string;
        /** Shown on the trigger when organizations is one page of search results. */
        selected?: Organization;
        /** Searches the orgs; the host answers by replacing organizations. Called with "" on open. */
        onSearch?: (query: string) => void;
        onCreate?: () => void;
        class?: string;
    }

    let {
        organizations,
        selectedId = $bindable(),
        selected,
        onSearch,
        onCreate,
        class: className = "",
    }: Props = $props();

    let query = $state("");

    let open = $state(false);
    let triggerEl = $state<HTMLButtonElement | null>(null);
    let menuEl = $state<HTMLDivElement | null>(null);
    let menuStyle = $state("");

    const selectedOrganization = $derived(
        selected ?? (organizations.find((o) => o.id === selectedId) || organizations[0]),
    );

    // With onCreate or onSearch the menu is useful even for a single org.
    const canSwitch = $derived(organizations.length > 1 || !!onCreate || !!onSearch);

    function toggle() {
        if (!canSwitch) return;
        open = !open;
        if (open && onSearch) {
            query = "";
            onSearch("");
        }
    }

    function select(id: string) {
        selectedId = id;
        open = false;
    }

    function handleOutsideClick(e: MouseEvent) {
        if (
            open &&
            triggerEl &&
            !triggerEl.contains(e.target as Node) &&
            menuEl &&
            !menuEl.contains(e.target as Node)
        ) {
            open = false;
        }
    }

    function handleKeyDown(e: KeyboardEvent) {
        if (e.key === "Escape") {
            open = false;
        }
    }

    async function updateMenuPosition() {
        if (!open || !triggerEl || !menuEl) return;
        await tick();

        const rect = triggerEl.getBoundingClientRect();
        menuStyle = `
            top: ${rect.bottom + 4}px;
            left: ${rect.left}px;
            width: ${rect.width}px;
        `;
    }

    $effect(() => {
        if (open) updateMenuPosition();
    });
</script>

<svelte:window
    onclickcapture={handleOutsideClick}
    onkeydown={handleKeyDown}
    onresize={updateMenuPosition}
    onscroll={updateMenuPosition}
/>

<div class="relative {className}">
    <button
        bind:this={triggerEl}
        onclick={toggle}
        aria-haspopup={canSwitch ? "menu" : undefined}
        aria-expanded={canSwitch ? open : undefined}
        class="
            flex w-full items-center justify-between rounded-[3px] p-2 text-left
            {canSwitch
            ? 'hover:bevel-neutral focus-visible:ring-ring focus:outline-none focus-visible:ring-2'
            : 'cursor-default'}
            {open ? 'bevel-neutral' : ''}
        "
    >
        <div class="flex min-w-0 items-center gap-3">
            {#if selectedOrganization?.logoUrl}
                <img
                    src={selectedOrganization.logoUrl}
                    alt={selectedOrganization.name}
                    class="h-8 w-8 rounded-[3px] object-cover"
                />
            {:else}
                <div
                    class="bg-surface-sunken text-on-surface-muted flex h-8 w-8 items-center justify-center rounded-[3px]"
                >
                    <BuildingComplex size={16} />
                </div>
            {/if}
            <div class="flex min-w-0 flex-col">
                <span class="text-on-surface truncate font-mono text-sm leading-none font-semibold"
                    >{selectedOrganization?.name}</span
                >
                <span class="text-on-surface-faint mt-1 truncate font-mono text-xs leading-none"
                    >{selectedOrganization?.id}</span
                >
            </div>
        </div>
        {#if canSwitch}
            <ChevronsUpDown size={16} class="text-on-surface-faint ml-2 shrink-0" />
        {/if}
    </button>

    {#if open && canSwitch}
        <div
            bind:this={menuEl}
            class="frost shadow-float fixed z-50 flex flex-col overflow-hidden rounded-[3px] border focus:outline-none"
            style={menuStyle}
        >
            <div
                class="text-2xs text-on-surface-faint px-3 pt-2.5 pb-1.5 font-mono font-medium tracking-[0.16em] uppercase"
            >
                Organizations
            </div>
            <!-- Search only pays off on long lists; keep it while a query is typed so it doesn't vanish mid-filter. -->
            {#if onSearch && (organizations.length > 7 || query)}
                <div class="px-2 pb-2">
                    <!-- svelte-ignore a11y_autofocus -->
                    <input
                        type="search"
                        bind:value={query}
                        oninput={() => onSearch(query)}
                        placeholder="Search organizations"
                        aria-label="Search organizations"
                        autofocus
                        class="border-outline bg-surface text-on-surface w-full rounded-[3px] border px-2 py-1 text-sm focus:outline-none"
                    />
                </div>
            {/if}
            <div class="max-h-60 overflow-y-auto px-1 pb-1">
                {#each organizations as org (org.id)}
                    {@const isSelected = org.id === selectedId}
                    <button
                        onclick={() => select(org.id)}
                        class="
                            hover:bevel-neutral focus-visible:bevel-neutral flex w-full items-center gap-3
                            rounded-[3px] px-2 py-1.5 text-left focus:outline-none
                        "
                    >
                        {#if org.logoUrl}
                            <img
                                src={org.logoUrl}
                                alt={org.name}
                                class="h-6 w-6 rounded-[3px] object-cover"
                            />
                        {:else}
                            <div
                                class="bg-surface-sunken text-on-surface-muted flex h-6 w-6 items-center justify-center rounded-[3px]"
                            >
                                <BuildingComplex size={14} />
                            </div>
                        {/if}
                        <span
                            class="flex-1 truncate font-mono text-sm {isSelected
                                ? 'text-on-surface'
                                : 'text-on-surface-muted'}"
                        >
                            {org.name}
                        </span>
                        {#if isSelected}
                            <Check size={14} class="text-primary" />
                        {/if}
                    </button>
                {/each}
            </div>

            {#if onCreate}
                <div class="border-outline-faint border-t p-1">
                    <button
                        type="button"
                        onclick={() => {
                            open = false;
                            onCreate();
                        }}
                        class="text-on-surface-muted hover:bevel-neutral hover:text-on-surface flex w-full items-center gap-3 rounded-[3px] px-2 py-1.5 font-mono text-sm"
                    >
                        <span class="flex h-6 w-6 items-center justify-center"
                            ><Plus size={14} /></span
                        >
                        <span>Create organization</span>
                    </button>
                </div>
            {/if}
        </div>
    {/if}
</div>
