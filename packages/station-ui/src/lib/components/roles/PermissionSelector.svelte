<script lang="ts">
    import { Lock, Shield } from "@lucide/svelte";
    import { SYSTEM_PERMISSIONS, can } from "@runwisp/station-common";
    import { Tabs } from "@runwisp/ui";
    import type { GranularPreset } from "./utils.js";
    import SystemPermissionsList from "./SystemPermissionsList.svelte";
    import GranularPermissions from "./GranularPermissions.svelte";

    let {
        selectedPermissions = $bindable([]),
        readOnly = false,
        granularPresets = [],
    } = $props<{
        selectedPermissions: string[];
        readOnly?: boolean;
        granularPresets?: GranularPreset[];
    }>();

    let activeTab = $state<"system" | "custom">("system");

    const isSystem = (id: string) => SYSTEM_PERMISSIONS.some((sp) => sp.id === id);

    // Counts what the role grants, so a wildcard counts every permission it covers.
    const selectedSystemCount = $derived(
        SYSTEM_PERMISSIONS.filter((p) => can(selectedPermissions, p.id)).length,
    );
    const customCount = $derived(selectedPermissions.filter((p: string) => !isSystem(p)).length);

    const tabs = $derived([
        {
            id: "system",
            label: "System permissions",
            icon: Lock,
            badge: selectedSystemCount > 0 ? selectedSystemCount : undefined,
        },
        {
            id: "custom",
            label: "Granular & custom",
            icon: Shield,
            badge: customCount > 0 ? customCount : undefined,
        },
    ]);
</script>

<div class="flex flex-col">
    <Tabs {tabs} bind:activeTab>
        {#snippet children(activeTab)}
            <div class="min-h-[300px] py-4">
                {#if activeTab === "system"}
                    <SystemPermissionsList {readOnly} bind:selectedPermissions />
                {:else}
                    <GranularPermissions {readOnly} {granularPresets} bind:selectedPermissions />
                {/if}
            </div>
        {/snippet}
    </Tabs>
</div>
