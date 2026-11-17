<script lang="ts">
    import { goto } from "$app/navigation";
    import { apiClient } from "#lib/api/client.js";
    import { unwrapVoid } from "#lib/api/errors.js";
    import { toast } from "@runwisp/ui/utils/toast.svelte.js";
    import { EmptyState, LinkButton } from "@runwisp/ui";
    import { Lock } from "@lucide/svelte";
    import { RoleCreatePage, type Role } from "@runwisp/station-ui";
    import { buildGranularPresets } from "#lib/permissions/granular-presets.js";
    import RequireOrg from "#lib/components/RequireOrg.svelte";
    import type { PageData } from "./$types";

    let { data }: { data: PageData } = $props();
    let user = $derived(data.user);

    async function handleSave(roleData: Partial<Role>) {
        if (!user?.activeOrgId) return;
        if (!roleData.name) return;
        const orgId = user.activeOrgId;
        // Throws on failure; RoleEditor shows the server's reason in its banner.
        unwrapVoid(
            await apiClient.POST("/api/v1/orgs/{orgId}/roles", {
                params: { path: { orgId } },
                body: {
                    name: roleData.name,
                    description: roleData.description || "",
                    permissions: roleData.permissions || [],
                },
            }),
        );
        toast.success("Role created");
        goto("/roles");
    }

    function handleBack() {
        goto("/roles");
    }
</script>

<RequireOrg {user}>
    {#if !user?.instance.grants.includes("custom_roles")}
        <div class="p-8">
            <EmptyState
                icon={Lock}
                title="Custom roles need a license"
                description="Community organizations use the default Owner, Developer, Operator and Viewer roles. With a license in force you can create your own and give access to single tasks and runners."
            >
                {#snippet actions()}
                    <LinkButton variant="ghost" href="/roles">Back to roles</LinkButton>
                    {#if user?.instance.operator}
                        <LinkButton variant="secondary" href="/station">Add a license</LinkButton>
                    {/if}
                {/snippet}
            </EmptyState>
        </div>
    {:else}
        <RoleCreatePage
            granularPresets={buildGranularPresets(user!.activeOrgId ?? "")}
            userPermissions={user!.permissions}
            onSave={handleSave}
            onBack={handleBack}
        />
    {/if}
</RequireOrg>
