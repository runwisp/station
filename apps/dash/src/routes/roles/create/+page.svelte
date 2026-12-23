<script lang="ts">
    import { goto } from "$app/navigation";
    import { apiClient } from "#lib/api/client.js";
    import { unwrapVoid } from "#lib/api/errors.js";
    import { Card, EmptyState, LinkButton, PageContainer } from "@runwisp/ui";
    import { PageTitle, RoleEditor, type Role } from "@runwisp/station-ui";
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
        goto("/roles");
    }

    function handleBack() {
        goto("/roles");
    }
</script>

<RequireOrg {user}>
    {#if !user?.instance.grants.includes("custom_roles")}
        <PageContainer>
            <PageTitle title="New role" parents={[{ label: "Roles", href: "/roles" }]} />
            <Card>
                <EmptyState title="Custom roles need a license">
                    {#snippet actions()}
                        {#if user?.instance.operator}
                            <LinkButton variant="secondary" href="/station"
                                >Add a license</LinkButton
                            >
                        {/if}
                    {/snippet}
                </EmptyState>
            </Card>
        </PageContainer>
    {:else}
        <RoleEditor
            licensed
            granularPresets={buildGranularPresets(user!.activeOrgId ?? "")}
            userPermissions={user!.permissions}
            onSave={handleSave}
            onBack={handleBack}
        />
    {/if}
</RequireOrg>
