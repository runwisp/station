<script lang="ts">
    import Eyebrow from "../Eyebrow.svelte";
    import { toastFailure } from "../../utils/toast-failure.js";
    import { onMount } from "svelte";
    import { slide } from "svelte/transition";
    import { Alert, AlertDialog, Input, Textarea, Heading, PageContainer } from "@runwisp/ui";
    import { UnsavedEditController } from "../../utils/unsaved-edit-controller.svelte.js";
    import EntityDetailHeader from "../EntityDetailHeader.svelte";
    import FormFooter from "../FormFooter.svelte";
    import PermissionSelector from "./PermissionSelector.svelte";
    import { Save, Users } from "@lucide/svelte";
    import {
        type GranularPreset,
        type Role,
        LICENSE_ROLES_REASON,
        MANAGE_ROLES_REASON,
        OWN_ROLE_REASON,
    } from "./utils.js";
    import { DEFAULT_ORG_ROLES, can } from "@runwisp/station-common";

    interface Props {
        /** The role to edit; without one the page creates a role. */
        role?: Role;
        userRoleIds?: string[];
        userPermissions: string[];
        /** A license is in force; without one roles are read-only. */
        licensed: boolean;
        onSave: (data: Partial<Role>) => Promise<void>;
        onDelete?: (id: string) => Promise<void>;
        onBack: () => void;
        granularPresets?: GranularPreset[];
    }

    let {
        role,
        userRoleIds = [],
        userPermissions,
        licensed,
        onSave,
        onDelete,
        onBack,
        granularPresets = [],
    }: Props = $props();

    const readOnlyReason = $derived.by(() => {
        if (!can(userPermissions, "org.manage.roles")) return MANAGE_ROLES_REASON;
        if (role && userRoleIds.includes(role.id)) return OWN_ROLE_REASON;
        if (!licensed) return LICENSE_ROLES_REASON;
        return undefined;
    });
    const readOnly = $derived(!!readOnlyReason);

    let name = $state("");
    let description = $state("");
    let selectedPermissions = $state<string[]>([]);

    let loading = $state(false);
    let error = $state<string | null>(null);

    let lastRoleId = $state<string | null>(null);

    $effect(() => {
        const roleId = role?.id ?? "";
        if (lastRoleId === roleId) return;
        lastRoleId = roleId;
        name = role?.name || "";
        description = role?.description || "";
        selectedPermissions = [...(role?.permissions ?? [])];
        error = null;
    });

    const isEdit = $derived(!!role);

    const hasChanges = $derived(
        name !== (role?.name || "") ||
            description !== (role?.description || "") ||
            JSON.stringify([...selectedPermissions].sort()) !==
                JSON.stringify([...(role?.permissions || [])].sort()),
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
            { label: isEdit ? name : "New role" },
        ]}
        meta={[
            ...(role?.memberCount
                ? [
                      {
                          label: `${role.memberCount} ${role.memberCount === 1 ? "member" : "members"}`,
                          icon: Users,
                          href: `/members?role=${encodeURIComponent(role.id)}`,
                      },
                  ]
                : []),
            ...(readOnlyReason
                ? [
                      ...(description ? [{ type: "text" as const, label: description }] : []),
                      { type: "badge", label: "Read only", variant: "warning" } as const,
                      { type: "text" as const, label: readOnlyReason },
                  ]
                : []),
        ]}
        deleteAction={role && onDelete && !readOnly
            ? {
                  label: "Delete role",
                  // The server refuses to delete a role someone still holds.
                  disabled: !!role.memberCount,
                  disabledReason: `${role.memberCount === 1 ? "1 member has" : `${role.memberCount} members have`} this role. Take it away from them first.`,
                  modalTitle: "Delete role?",
                  modalDescription: `Delete the role "${name}"? This can't be undone.`,
                  onDelete: async () => {
                      loading = true;
                      try {
                          await onDelete(role.id);
                          onBack();
                      } catch (e: unknown) {
                          toastFailure(e, "Couldn't delete the role.");
                          loading = false;
                      }
                  },
              }
            : undefined}
        primaryAction={isEdit && !readOnly
            ? {
                  label: "Save changes",
                  icon: Save,
                  onClick: handleSave,
                  loading: loading,
                  disabled: !name || !hasChanges,
              }
            : undefined}
    />

    <!-- Error Banner -->
    {#if error}
        <!-- A new role is saved from the page's end; the error shows at its top. -->
        <div transition:slide {@attach (el) => el.scrollIntoView({ block: "end" })}>
            <Alert variant="danger" title="Couldn't save the role">{error}</Alert>
        </div>
    {/if}

    <!-- Main Content Grid -->
    <div class="grid gap-5 {readOnly ? '' : 'lg:grid-cols-[340px_1fr]'}">
        <!-- Left Column: Details. Read-only puts name, description and the
             reason in the header instead of a disabled form. -->
        {#if !readOnly}
            <div>
                <div class="space-y-5 lg:sticky lg:top-6">
                    <!-- Info Card -->
                    <section class="bg-surface-raised shadow-card rounded-[3px] px-5 pt-6 pb-5">
                        <Heading level={2} size="sm" class="mb-5">Role details</Heading>

                        <div class="space-y-5">
                            <Input
                                label="Role name"
                                id="name"
                                bind:value={name}
                                placeholder="e.g. Deployment manager"
                                maxlength={64}
                                class="font-medium"
                            />

                            <Textarea
                                label="Description"
                                id="description"
                                bind:value={description}
                                placeholder="e.g. Deploys and restarts production tasks"
                                rows={4}
                                class="resize-none"
                            />
                        </div>
                    </section>
                </div>
            </div>
        {/if}

        <!-- Right Column: Permissions -->
        <div class="min-w-0">
            <section class="bg-surface-raised shadow-card overflow-hidden rounded-[3px]">
                <div class="px-5 pt-6">
                    <Heading level={2} size="sm">Permissions</Heading>
                </div>

                <div class="px-5 pt-5 pb-6">
                    {#if !readOnly}
                        <div class="mb-4 flex flex-wrap items-center gap-2">
                            <Eyebrow as="span">Presets</Eyebrow>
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
                    <PermissionSelector bind:selectedPermissions {readOnly} {granularPresets} />
                </div>
            </section>
        </div>
    </div>

    {#if !isEdit && !readOnly}
        <FormFooter
            label="Create role"
            reason={name.trim() ? "" : "Needs a name"}
            {loading}
            onclick={handleSave}
        />
    {/if}
</PageContainer>

<AlertDialog
    bind:open={editController.leaveGuardModalOpen}
    title="Leave with unsaved changes?"
    description="Your edits to this role haven't been saved."
    confirmLabel="Leave without saving"
    cancelLabel="Stay"
    onConfirm={() => editController.confirmLeaveNavigation()}
    onCancel={() => editController.cancelLeaveNavigation()}
/>
