<script lang="ts">
    import { Input } from "@runwisp/ui";
    import { fly } from "svelte/transition";
    import { Check, Search, Server, Shield, Activity } from "@lucide/svelte";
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
        if (readOnly) return;
        if (selectedPermissions.includes(id)) {
            selectedPermissions = selectedPermissions.filter((p: string) => p !== id);
        } else {
            selectedPermissions = [...selectedPermissions, id];
        }
    }

    function toggleGroup(groupName: string) {
        if (readOnly) return;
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

    const GROUP_ICONS: Record<string, Component> = {
        Organization: Shield,
        Members: Shield,
        Tasks: Server,
        Runs: Activity,
        Runners: Server,
        Logs: Activity,
    };
</script>

<div class="space-y-8" in:fly={{ y: 10, duration: 300, delay: 100 }}>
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
                        class="group-hover/section:text-on-surface border-outline-faint bg-surface-raised text-on-surface-muted group-hover/section:border-outline-hover flex h-8 w-8 items-center justify-center rounded-md border shadow-sm transition-colors"
                    >
                        <GroupIcon size={16} strokeWidth={2} />
                    </div>
                    <h3 class="font-semibold">{group}</h3>
                </div>
                {#if !readOnly}
                    <!-- Hover-revealed only where there is hover; touch and keyboard always see it. -->
                    <button
                        class="hover:text-on-surface text-on-surface-muted text-xs font-medium transition-opacity focus-visible:opacity-100 pointer-fine:opacity-0 pointer-fine:group-hover/section:opacity-100"
                        aria-label={`${perms.every((p) => selectedPermissions.includes(p.id)) ? "Clear" : "Select all"} ${group} permissions`}
                        onclick={() => toggleGroup(group)}
                    >
                        {perms.every((p) => selectedPermissions.includes(p.id)) ? "None" : "All"}
                    </button>
                {/if}
            </div>

