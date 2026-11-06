<script lang="ts">
    import { Badge, StatusIndicator, Button, Dropdown, AlertDialog } from "@runwisp/ui";
    import { publishTrail, type TrailItem } from "../page-trail.svelte.js";
    import { getSaveShortcutText } from "../utils/keyboard.js";
    import { Ellipsis, Trash } from "@lucide/svelte";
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
        id,
        breadcrumbItems = [],
        icon: Icon,
        meta = [],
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
        id?: string;
        breadcrumbItems?: TrailItem[];
        icon?: Component;
        meta?: HeaderMetaItem[];
        primaryAction?: Action;
        secondaryAction?: Action;
        dropdownActions?: DropdownAction[];
        deleteAction?: DeleteAction;
        /** Extra header buttons, rendered before the secondary action. */
        actions?: Snippet;
    }>();

    // The trail shows in the top bar, not above the title.
    publishTrail(() => breadcrumbItems);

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

<div class="flex flex-col">
    <div
        class="border-outline/50 sticky top-0 z-20 -mx-4 flex flex-col gap-4 border-b px-4 py-4 backdrop-blur-xl transition-all md:-mx-8 md:flex-row md:items-center md:justify-between md:gap-6 md:px-8"
    >
        <div class="flex items-center gap-4">
            {#if Icon}
                <!-- Hidden on phones, where it pushes the title to wrap mid-name. -->
                <div
                    class="border-outline/80 bg-surface-raised relative hidden h-11 w-11 shrink-0 items-center justify-center rounded-md border shadow-sm sm:flex"
                >
                    <Icon size={20} class="text-on-surface-muted" strokeWidth={1.75} />
                </div>
            {/if}
            <div class="min-w-0 flex-1">
                <div class="flex flex-wrap items-center gap-3">
                    <!-- wrap-anywhere: a long name without hyphens wraps instead
                         of pushing the page sideways. The prefix stays whole,
                         and <wbr> lets the name start on the next line. -->
                    <h1
                        class="text-on-surface min-w-0 text-2xl leading-tight font-bold tracking-tight wrap-anywhere"
                    >
                        {#if titlePrefix && titlePrefixHref}<a
                                href={titlePrefixHref}
                                class="text-on-surface-muted hover:text-primary font-semibold whitespace-nowrap hover:underline"
                                >{titlePrefix}</a
                            ><wbr />{:else if titlePrefix}<span
                                class="text-on-surface-muted font-semibold whitespace-nowrap"
                                >{titlePrefix}</span
                            ><wbr />{/if}{title}
                    </h1>
                    {#if id}
                        <Badge variant="default" outline class="font-mono text-xs tracking-wide"
                            >{id}</Badge
                        >
                    {/if}
                </div>
                {#if meta.length > 0}
                    <div
                        class="text-on-surface-muted mt-1.5 flex flex-wrap items-center gap-x-4 gap-y-2 text-sm"
                    >
                        {#each meta as item, idx (`${item.type ?? "text"}:${item.label}:${idx}`)}
                            {#if !item.type || item.type === "text"}
                                <span class="flex items-center gap-1.5 {item.color || ''}">
                                    {#if item.icon}
                                        <item.icon size={14} class="opacity-60" strokeWidth={2} />
                                    {/if}
                                    <span class="leading-tight">{item.label}</span>
                                </span>
                            {:else if item.type === "badge"}
                                <Badge
                                    variant={item.variant || "default"}
                                    class="font-mono text-xs shadow-sm"
                                >
                                    {item.label}
                                </Badge>
                            {:else if item.type === "status"}
                                <StatusIndicator
                                    status={item.variant || "paused"}
                                    label={item.label}
                                />
                            {/if}
                        {/each}
                    </div>
                {/if}
            </div>
        </div>

        {#if actions || primaryAction || secondaryAction || finalDropdownActions.length > 0}
            <div class="flex shrink-0 flex-wrap items-center gap-2 self-start md:self-center">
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
                        onclick={secondaryAction.onClick}
                        loading={secondaryAction.loading}
                        disabled={secondaryAction.disabled}
                        title={secondaryAction.title}
                        icon={SecondaryActionIcon ? secondaryButtonIcon : undefined}
                    >
                        {secondaryAction.label}
                    </Button>
                {/if}

                {#if finalDropdownActions.length > 0}
                    <!-- Dropdown renders the trigger inside its own button, so the
                         icon goes in bare; a Button here would nest buttons. -->
                    <Dropdown items={finalDropdownActions} triggerLabel="More actions">
                        {#snippet trigger()}
                            <Ellipsis size={20} strokeWidth={2} />
                        {/snippet}
                    </Dropdown>
                {/if}

                {#if (actions || secondaryAction || finalDropdownActions.length > 0) && primaryAction}
                    <div
                        class="via-outline mx-1 h-8 w-px bg-gradient-to-b from-transparent to-transparent"
                    ></div>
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
                            <span
                                class="border-primary/30 bg-wisp-700/30 text-wisp-100 ml-1.5 inline-flex items-center rounded border px-1 font-mono text-[10px] opacity-80"
                            >
                                {primaryAction.shortcut === true
                                    ? getSaveShortcutText()
                                    : primaryAction.shortcut}
                            </span>
                        {/if}
                    </Button>
                {/if}
            </div>
        {/if}
    </div>
</div>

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
