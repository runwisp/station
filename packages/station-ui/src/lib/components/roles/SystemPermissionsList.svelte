<script lang="ts">
    import { Input } from "@runwisp/ui";
    import {
        Bell,
        Check,
        ListTodo,
        Play,
        ScrollText,
        Search,
        Server,
        Settings,
        Shield,
        Users,
    } from "@lucide/svelte";
    import { type Permission, can, groupPermissions } from "@runwisp/station-common";
    import type { Component } from "svelte";

    let {
        systemPermissions,
        selectedPermissions = $bindable([]),
        readOnly = false,
    } = $props<{
        systemPermissions: Permission[];
        selectedPermissions: string[];
        readOnly?: boolean;
    }>();

    let searchQuery = $state("");

    const grouped = $derived(groupPermissions(systemPermissions));

    const filteredGroups = $derived.by(() => {
        if (!searchQuery) return grouped;
        const lowerQ = searchQuery.toLowerCase();
        const result: Record<string, Permission[]> = {};

        for (const [group, perms] of Object.entries(grouped)) {
            const matching = perms.filter(
                (p) =>
                    p.label.toLowerCase().includes(lowerQ) ||
                    p.id.toLowerCase().includes(lowerQ) ||
                    group.toLowerCase().includes(lowerQ),
            );
            if (matching.length > 0) {
                result[group] = matching;
            }
        }
        return result;
    });

    function togglePermission(id: string) {
        if (selectedPermissions.includes(id)) {
            selectedPermissions = selectedPermissions.filter((p: string) => p !== id);
        } else {
            selectedPermissions = [...selectedPermissions, id];
        }
    }

    function toggleGroup(groupName: string) {
        const groupPerms = grouped[groupName].map((p) => p.id);
        const allSelected = groupPerms.every((p) => selectedPermissions.includes(p));

        if (allSelected) {
            selectedPermissions = selectedPermissions.filter(
                (p: string) => !groupPerms.includes(p),
            );
        } else {
            selectedPermissions = [...new Set([...selectedPermissions, ...groupPerms])];
        }
    }

    // Same icons as the sidebar where a page exists for the group.
    const GROUP_ICONS: Record<string, Component> = {
        Organization: Settings,
        Members: Users,
        Tasks: ListTodo,
        Runs: Play,
        Logs: ScrollText,
        Runners: Server,
        Notifications: Bell,
    };

    // Read-only shows what the role grants, wildcards resolved, and nothing else.
    const grantedGroups = $derived(
        Object.entries(grouped)
            .map(
                ([group, perms]) =>
                    [group, perms.filter((p) => can(selectedPermissions, p.id))] as const,
            )
            .filter(([, perms]) => perms.length > 0),
    );
</script>

{#if readOnly}
    <div class="grid gap-6 sm:grid-cols-2 xl:grid-cols-3">
        {#each grantedGroups as [group, perms] (group)}
            {@const GroupIcon = GROUP_ICONS[group] || Shield}
            <div>
                <h3 class="text-on-surface mb-2 flex items-center gap-2 text-sm font-semibold">
                    <GroupIcon size={14} class="text-on-surface-muted" />
                    {group}
                </h3>
                <ul class="text-on-surface-muted space-y-1 text-sm">
                    {#each perms as perm (perm.id)}
                        <li>{perm.label}</li>
                    {/each}
                </ul>
            </div>
        {:else}
            <p class="text-on-surface-muted text-sm">No system permissions.</p>
        {/each}
    </div>
{:else}
    <div class="space-y-8">
        <!-- Search Bar -->
        <Input
            bind:value={searchQuery}
            aria-label="Filter system permissions"
            placeholder="Filter system permissions…"
        >
            {#snippet leadingIcon()}<Search size={16} />{/snippet}
        </Input>
        {#each Object.entries(filteredGroups) as [group, perms] (group)}
            {@const GroupIcon = GROUP_ICONS[group] || Shield}
            <div class="group/section">
                <div class="mb-4 flex items-center justify-between">
                    <div class="text-on-surface flex items-center gap-2">
                        <div
                            class="group-hover/section:text-on-surface border-outline-faint bg-surface-raised text-on-surface-muted group-hover/section:border-outline-hover flex h-8 w-8 items-center justify-center rounded-[3px] border"
                        >
                            <GroupIcon size={16} strokeWidth={2} />
                        </div>
                        <h3 class="font-semibold">{group}</h3>
                    </div>
                    <!-- Hover-revealed only where there is hover; touch and keyboard always see it. -->
                    <button
                        class="hover:text-on-surface text-on-surface-muted text-xs font-medium focus-visible:opacity-100 pointer-fine:opacity-0 pointer-fine:group-hover/section:opacity-100"
                        aria-label={`${perms.every((p) => selectedPermissions.includes(p.id)) ? "Clear" : "Select all"} ${group} permissions`}
                        onclick={() => toggleGroup(group)}
                    >
                        {perms.every((p) => selectedPermissions.includes(p.id)) ? "None" : "All"}
                    </button>
                </div>

                <div class="grid grid-cols-1 gap-3 sm:grid-cols-2 lg:grid-cols-3">
                    {#each perms as perm (perm.id)}
                        {@const explicit = selectedPermissions.includes(perm.id)}
                        <!-- Granted by a wildcard ("tasks.*"): shown as checked, not toggleable. -->
                        {@const implied = !explicit && can(selectedPermissions, perm.id)}
                        {@const isSelected = explicit || implied}
                        <button
                            onclick={() => togglePermission(perm.id)}
                            disabled={implied}
                            title={implied ? "Included by a wildcard permission" : undefined}
                            class="group relative flex items-start gap-3 rounded-[3px] border p-3 text-left
                                    {isSelected
                                ? 'bevel-primary border-transparent'
                                : 'border-outline bg-surface-raised hover:border-outline-hover'}
                                    cursor-pointer"
                        >
                            <!-- Check Integration -->
                            <div
                                class="mt-0.5 flex h-4 w-4 shrink-0 items-center justify-center rounded-[3px] border
                                        {isSelected
                                    ? 'border-primary bg-primary-soft'
                                    : 'border-outline-hover bg-surface group-hover:bg-surface-raised'}"
                            >
                                {#if isSelected}
                                    <Check size={10} class="text-primary" strokeWidth={3} />
                                {/if}
                            </div>

                            <div class="flex-1">
                                <p
                                    class="text-sm font-medium {isSelected
                                        ? 'text-primary-soft-text'
                                        : 'text-on-surface'}"
                                >
                                    {perm.label}
                                    {#if implied}
                                        <span class="text-on-surface-muted text-xs font-normal"
                                            >(via wildcard)</span
                                        >
                                    {/if}
                                </p>
                                <code
                                    class="mt-0.5 block text-[10px] {isSelected
                                        ? 'text-primary'
                                        : 'text-on-surface-faint'}">{perm.id}</code
                                >
                            </div>
                        </button>
                    {/each}
                </div>
            </div>
        {/each}

        {#if Object.keys(filteredGroups).length === 0}
            <div
                class="text-on-surface-faint flex flex-col items-center justify-center py-12 text-center"
            >
                <Search size={32} class="mb-3 opacity-50" />
                <p>No permissions match "{searchQuery}"</p>
            </div>
        {/if}
    </div>
{/if}
