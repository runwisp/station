<script lang="ts">
    import { Badge, StatusIndicator, Button, Dropdown, AlertDialog } from "@runwisp/ui";
    import { publishStrip, publishTrail, type TrailItem } from "../page-trail.svelte.js";
    import { getSaveShortcutText } from "../utils/keyboard.js";
    import { Ellipsis, Server, Trash } from "@lucide/svelte";
    import type { Component, Snippet } from "svelte";

    type BadgeVariant = "default" | "primary" | "success" | "warning" | "danger" | "info";
    type StatusVariant =
        "running" | "success" | "failed" | "pending" | "paused" | "scheduled" | "cancelled";
    export type HeaderMetaItem =
        | {
              type?: "text";
              label: string;
              icon?: Component;
              color?: string; // For text type
              /** Makes the item a link. */
              href?: string;
              /** Hover text. */
              title?: string;
              variant?: never;
          }
        | {
              type: "badge";
              label: string;
              icon?: Component;
              color?: never;
              variant?: BadgeVariant;
          }
        | {
              type: "status";
              label: string;
              icon?: Component;
              color?: never;
              variant?: StatusVariant;
          };

    export interface Action {
        label: string;
        onClick: () => void | Promise<void>;
        loading?: boolean;
        disabled?: boolean;
        title?: string;
        icon?: Component;
        shortcut?: boolean | string;
        dot?: boolean;
    }

    export interface DropdownAction {
        label?: string;
        icon?: Component;
        onClick?: () => void;
        danger?: boolean;
        divider?: boolean;
        disabled?: boolean;
        title?: string;
    }

    export interface DeleteAction {
        label?: string;
        modalTitle?: string;
        modalDescription?: string;
        onDelete: () => void | Promise<void>;
        /** When set, the delete item is shown disabled (with `disabledReason` as its tooltip) and never opens the confirm modal. */
        disabled?: boolean;
        disabledReason?: string;
    }

    let {
        title,
        titlePrefix,
        titlePrefixHref,
        lead,
        id,
        breadcrumbItems = [],
        icon: Icon,
        meta = [],
        description,
        primaryAction,
        secondaryAction,
        dropdownActions = [],
        deleteAction,
        actions,
    } = $props<{
        title: string;
        /** Muted lead-in that never wraps mid-word, e.g. a task's "runner/". */
        titlePrefix?: string;
        /** Makes the prefix a link (e.g. the runner a task belongs to). */
        titlePrefixHref?: string;
        /** Drawn where the prefix link goes, in its place (a picker, say). */
        lead?: Snippet;
        id?: string;
        breadcrumbItems?: TrailItem[];
        icon?: Component;
        meta?: HeaderMetaItem[];
        /** One muted line after the meta, cut to fit (full text on hover). */
        description?: string;
        primaryAction?: Action;
        secondaryAction?: Action;
        dropdownActions?: DropdownAction[];
        deleteAction?: DeleteAction;
        /** Extra header buttons, rendered before the secondary action. */
        actions?: Snippet;
    }>();

    // The trail shows in the top bar, not above the title.
    publishTrail(() => breadcrumbItems);
    // A page with nothing but its title (Connect runner) gets only the
    // screen-reader heading: an empty strip would still pad the top bar.
    const hasStrip = $derived(
        !!(Icon || lead || (titlePrefix && titlePrefixHref) || id || meta.length || description) ||
            !!(actions || primaryAction || secondaryAction) ||
            dropdownActions.length > 0 ||
            !!deleteAction,
    );
    publishStrip(() => (hasStrip ? strip : titleOnly));

    let deleteModalOpen = $state(false);

    function openDeleteModal() {
        deleteModalOpen = true;
    }

    /**
     * Merges delete action into dropdown actions.
     */
    let finalDropdownActions = $derived.by(() => {
        if (!deleteAction) return dropdownActions;

        const list: DropdownAction[] = [...dropdownActions];
        if (list.length > 0) {
            list.push({ divider: true });
        }

        list.push({
            label: deleteAction.label || "Delete",
            icon: Trash,
            onClick: openDeleteModal,
            danger: true,
            disabled: deleteAction.disabled,
            title: deleteAction.disabled ? deleteAction.disabledReason : undefined,
        });

        return list;
    });
</script>

<!-- Drawn in the top bar's card, under the trail (publishStrip): the trail
     names the page, the strip carries its state and actions. The title stays
     for screen readers. -->
{#snippet titleOnly()}
    <h1 class="sr-only">{titlePrefix ?? ""}{title}</h1>
{/snippet}

{#snippet strip()}
    <div
        class="flex flex-wrap items-center justify-between gap-x-6 gap-y-3 px-4 pt-0.5 pb-3 md:min-h-12 lg:flex-nowrap lg:px-6"
    >
        <h1 class="sr-only">{titlePrefix ?? ""}{title}</h1>
        <div
            class="text-on-surface-muted flex min-w-0 flex-wrap items-center gap-x-4 gap-y-2 text-[13px] leading-5"
        >
            {#if Icon}
                <Icon size={15} class="text-on-surface-faint -mr-1.5 shrink-0" strokeWidth={1.75} />
            {/if}
            {#if lead}
                {@render lead()}
            {:else if titlePrefix && titlePrefixHref}
                <a
                    href={titlePrefixHref}
                    class="hover:text-primary flex items-center gap-1.5 font-mono"
                    title="Open {titlePrefix.replace(/\/$/, '')}"
                >
                    <Server size={14} class="opacity-60" strokeWidth={2} />
                    {titlePrefix.replace(/\/$/, "")}
                </a>
            {/if}
            {#if id}
                <Badge variant="default" outline class="text-xs">{id}</Badge>
            {/if}
            {#each meta as item, idx (`${item.type ?? "text"}:${item.label}:${idx}`)}
                {#if !item.type || item.type === "text"}
                    <svelte:element
                        this={item.href ? "a" : "span"}
                        href={item.href}
                        title={item.title}
                        class="flex items-center gap-1.5 {item.href
                            ? 'hover:text-primary'
                            : ''} {item.color || ''}"
                    >
                        {#if item.icon}
                            <item.icon size={14} class="opacity-60" strokeWidth={2} />
                        {/if}
                        <span>{item.label}</span>
                    </svelte:element>
                {:else if item.type === "badge"}
                    <Badge variant={item.variant || "default"}>{item.label}</Badge>
                {:else if item.type === "status"}
                    <StatusIndicator status={item.variant || "paused"} label={item.label} />
                {/if}
            {/each}
            {#if description}
                <!-- Fills the gap before the actions; under 8rem it wraps to its own line. -->
                <span
                    class="text-on-surface-faint min-w-32 flex-1 basis-0 truncate"
                    title={description}>{description}</span
                >
            {/if}
        </div>

        {#if actions || primaryAction || secondaryAction || finalDropdownActions.length > 0}
            <div class="flex shrink-0 flex-wrap items-center gap-2">
                {@render actions?.()}
                {#if secondaryAction}
                    {@const SecondaryActionIcon = secondaryAction.icon}
                    {#snippet secondaryButtonIcon()}
                        {#if SecondaryActionIcon}
                            <SecondaryActionIcon size={16} strokeWidth={2} />
                        {/if}
                    {/snippet}
                    <Button
                        variant="secondary"
                        size="sm"
                        onclick={secondaryAction.onClick}
                        loading={secondaryAction.loading}
                        disabled={secondaryAction.disabled}
                        title={secondaryAction.title}
                        icon={SecondaryActionIcon ? secondaryButtonIcon : undefined}
                    >
                        {secondaryAction.label}
                    </Button>
                {/if}

                {#if primaryAction}
                    {@const PrimaryActionIcon = primaryAction.icon}
                    {#snippet primaryButtonIcon()}
                        {#if PrimaryActionIcon}
                            <PrimaryActionIcon size={16} strokeWidth={2} />
                        {/if}
                    {/snippet}
                    <Button
                        variant="primary"
                        size="sm"
                        onclick={primaryAction.onClick}
                        loading={primaryAction.loading}
                        disabled={primaryAction.disabled}
                        title={primaryAction.title}
                        icon={PrimaryActionIcon ? primaryButtonIcon : undefined}
                    >
                        {#if primaryAction.dot && !primaryAction.icon}
                            <span class="bg-warning h-1.5 w-1.5 shrink-0 rounded-full"></span>
                        {/if}
                        {primaryAction.label}
                        {#if primaryAction.shortcut && primaryAction.dot}
                            <kbd
                                class="border-primary/25 text-primary/70 ml-1 inline-flex items-center rounded-[3px] border px-1 font-mono text-[10px] leading-4"
                            >
                                {primaryAction.shortcut === true
                                    ? getSaveShortcutText()
                                    : primaryAction.shortcut}
                            </kbd>
                        {/if}
                    </Button>
                {/if}

                {#if finalDropdownActions.length > 0}
                    <!-- Dropdown renders the trigger inside its own button, so the
                         icon goes in bare; a Button here would nest buttons. -->
                    <Dropdown items={finalDropdownActions} triggerLabel="More actions">
                        {#snippet trigger()}
                            <Ellipsis size={18} strokeWidth={2} />
                        {/snippet}
                    </Dropdown>
                {/if}
            </div>
        {/if}
    </div>
{/snippet}

{#if deleteAction}
    <AlertDialog
        bind:open={deleteModalOpen}
        title={deleteAction.modalTitle || "Delete entity?"}
        description={deleteAction.modalDescription ||
            "Are you sure you want to delete this? This action cannot be undone."}
        confirmLabel={deleteAction.label || "Delete"}
        onConfirm={deleteAction.onDelete}
    />
{/if}
