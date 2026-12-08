<script lang="ts">
    import { onMount } from "svelte";
    import { slide } from "svelte/transition";
    import { Alert, AlertDialog, Input, Textarea, Heading, PageContainer } from "@runwisp/ui";
    import { UnsavedEditController } from "../../utils/unsaved-edit-controller.svelte.js";
    import EntityDetailHeader from "../EntityDetailHeader.svelte";
    import PermissionSelector from "./PermissionSelector.svelte";
    import { Save, LockKeyhole, Shield } from "@lucide/svelte";
    import { type GranularPreset } from "./utils.js";
    import type { Role } from "./utils.js";
    import { SYSTEM_PERMISSIONS, DEFAULT_ORG_ROLES } from "@runwisp/station-common";

    interface Props {
        initialRole?: Partial<Role>;
        mode?: "create" | "edit";
        readOnly?: boolean;
        onSave: (data: Partial<Role>) => Promise<void>;
        onDelete?: (id: string) => Promise<void>;
        onBack: () => void;
        systemPermissions?: typeof SYSTEM_PERMISSIONS;
        granularPresets?: GranularPreset[];
        readOnlyReason?: string;
    }

    let {
        initialRole,
        mode = "create",
        readOnly = false,
        onSave,
        onDelete,
        onBack,
        systemPermissions = SYSTEM_PERMISSIONS,
        granularPresets = [],
        readOnlyReason,
    }: Props = $props();

    let name = $state("");
    let description = $state("");
    let selectedPermissions = $state<string[]>([]);

    let loading = $state(false);
    let error = $state<string | null>(null);

    let lastRoleKey = $state<string | null>(null);

    $effect(() => {
        const roleKey = `${mode}:${initialRole?.id ?? ""}`;
        if (lastRoleKey === roleKey) return;
        lastRoleKey = roleKey;
        name = initialRole?.name || "";
        description = initialRole?.description || "";
        selectedPermissions = initialRole?.permissions ? [...initialRole.permissions] : [];
        error = null;
    });

    const isEdit = $derived(mode === "edit");

    const hasChanges = $derived(
        name !== (initialRole?.name || "") ||
            description !== (initialRole?.description || "") ||
            JSON.stringify([...selectedPermissions].sort()) !==
                JSON.stringify([...(initialRole?.permissions || [])].sort()),
    );

    // Warn before leaving with unsaved edits (links, back/forward, reload).
    const editController = new UnsavedEditController();
    onMount(() =>
        editController.attachNavigationProtection(() =>
            editController.shouldBlockNavigation(!readOnly && hasChanges && !loading),
        ),
    );

    async function handleSave() {
        if (!name.trim()) {
            error = "Role name is required";
            return;
        }

        loading = true;
        error = null;
        try {
            await onSave({
                name,
                description,
                permissions: selectedPermissions,
            });
        } catch (e: unknown) {
            error = e instanceof Error ? e.message : "Failed to save role";
        } finally {
            loading = false;
        }
    }
</script>

<PageContainer class="space-y-5">
    <EntityDetailHeader
        title={isEdit ? name : "New role"}
        breadcrumbItems={[
            { label: "Roles", href: "/roles" },
            { label: isEdit ? name : "Create role" },
        ]}
        icon={Shield}
        meta={[
            ...(isEdit
                ? []
                : [
                      {
                          type: "text" as const,
                          label: "Define a new role and assign permissions.",
                          color: "text-on-surface-muted",
                      },
                  ]),
            ...(readOnly
                ? [
                      {
                          type: "badge",
                          label: "Read only",
                          variant: "warning",
                      } as const,
                  ]
                : []),
        ]}
        deleteAction={isEdit && onDelete && !readOnly
            ? {
                  label: "Delete role",
                  // The server refuses to delete a role someone still holds.
                  disabled: !!initialRole?.memberCount,
                  disabledReason: `${initialRole?.memberCount === 1 ? "1 member has" : `${initialRole?.memberCount} members have`} this role. Take it away from them first.`,
                  modalTitle: "Delete role?",
                  modalDescription: `Delete the role "${name}"? This can't be undone.`,
                  onDelete: async () => {
                      if (!initialRole?.id) return;
                      loading = true;
                      try {
                          await onDelete(initialRole.id);
                          onBack();
                      } catch (e: unknown) {
                          error = e instanceof Error ? e.message : "Failed to delete role";
                          loading = false;
                      }
                  },
              }
            : undefined}
        primaryAction={!readOnly
            ? {
                  label: isEdit ? "Save changes" : "Create role",
                  icon: Save,
                  onClick: handleSave,
                  loading: loading,
                  disabled: !name || (!hasChanges && isEdit),
              }
            : undefined}
    />

    <!-- Error Banner -->
    {#if error}
        <div transition:slide>
            <Alert variant="danger" title="Couldn't save the role">{error}</Alert>
        </div>
    {/if}

    <!-- Main Content Grid -->
    <div class="grid gap-5 lg:grid-cols-[340px_1fr]">
        <!-- Left Column: Details -->
        <div>
            <div class="space-y-5 lg:sticky lg:top-6">
                <!-- Info Card -->
                <section class="bg-surface-raised shadow-card rounded-[3px] px-5 pt-6 pb-5">
                    <Heading level={2} size="sm" class="mb-5">Role details</Heading>

                    <div class="space-y-5">
                        <div class="focus-within:text-primary space-y-1.5">
                            <label
                                for="name"
                                class="text-on-surface-muted font-mono text-[11px] font-medium tracking-[0.14em] uppercase"
                            >
                                Role name
                            </label>
                            <Input
                                id="name"
                                bind:value={name}
                                placeholder="e.g. Deployment manager"
                                maxlength={64}
                                class="font-medium"
                                disabled={readOnly}
                            />
                        </div>

                        <div class="space-y-1.5">
                            <label
                                for="description"
                                class="text-on-surface-muted font-mono text-[11px] font-medium tracking-[0.14em] uppercase"
                            >
                                Description
                            </label>
                            <Textarea
                                id="description"
                                bind:value={description}
                                placeholder="e.g. Deploys and restarts production tasks"
                                rows={4}
                                disabled={readOnly}
                                class="resize-none"
                            />
                        </div>
                    </div>
                </section>

                {#if readOnly}
                    <div class="text-warning-soft-text bevel-warning-soft-text rounded-[3px] p-4">
                        <div class="flex gap-3">
                            <LockKeyhole size={20} class="mt-0.5 shrink-0" />
                            <div class="text-sm">
                                <span class="font-bold">Access restricted.</span>
                                <p class="mt-1 opacity-90">
                                    {readOnlyReason || "You cannot edit this role."}
                                </p>
                            </div>
                        </div>
                    </div>
                {/if}
            </div>
        </div>

        <!-- Right Column: Permissions -->
        <div class="min-w-0">
            <section class="bg-surface-raised shadow-card overflow-hidden rounded-[3px]">
                <div class="flex items-start justify-between gap-3 px-5 pt-6">
                    <div>
                        <Heading level={2} size="sm">Permissions</Heading>
                        <p class="text-on-surface-muted mt-1 text-sm">
                            What members with this role can do.
                        </p>
                    </div>
                    <span class="text-on-surface-faint font-mono text-xs tabular-nums">
                        {selectedPermissions.length} selected
                    </span>
                </div>

                <div class="px-5 pt-5 pb-6">
                    {#if !readOnly}
                        <div class="mb-4 flex flex-wrap items-center gap-2">
                            <span
                                class="text-on-surface-faint font-mono text-[11px] tracking-[0.14em] uppercase"
                                >Presets</span
                            >
                            {#each DEFAULT_ORG_ROLES as preset (preset.name)}
                                <button
                                    type="button"
                                    onclick={() => {
                                        selectedPermissions = [...preset.permissions];
                                    }}
                                    title={preset.description}
                                    class="bevel-neutral text-on-surface hover:bevel-primary hover:text-primary rounded-[3px] px-2.5 py-1 font-mono text-xs"
                                >
                                    {preset.name}
                                </button>
                            {/each}
                        </div>
                    {/if}
                    <PermissionSelector
                        {systemPermissions}
                        bind:selectedPermissions
                        {readOnly}
                        {granularPresets}
                    />
                </div>
            </section>
        </div>
    </div>
</PageContainer>

<AlertDialog
    bind:open={editController.leaveGuardModalOpen}
    title="Leave with unsaved changes?"
    description="Your edits to this role haven't been saved."
    confirmLabel="Leave without saving"
    cancelLabel="Stay"
    confirmVariant="danger"
    onConfirm={() => editController.confirmLeaveNavigation()}
    onCancel={() => editController.cancelLeaveNavigation()}
/>
