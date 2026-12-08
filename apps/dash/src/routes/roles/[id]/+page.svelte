<script lang="ts">
    import { pageTitle } from "#lib/page-title.svelte.js";
    import { page } from "$app/state";
    import { goto } from "$app/navigation";
    import { apiClient } from "#lib/api/client.js";
    import { errorMessage, unwrapVoid } from "#lib/api/errors.js";
    import { ErrorState, LinkButton } from "@runwisp/ui";
    import { toast } from "@runwisp/ui/utils/toast.svelte.js";
    import { RoleDetailPage, type Role } from "@runwisp/station-ui";
    import { buildGranularPresets } from "#lib/permissions/granular-presets.js";
    import { fetchRoleDetail } from "#lib/role-detail.js";
    import type { PageData } from "./$types";

    let { data }: { data: PageData } = $props();
    let user = $derived(data.user);
    const roleId = $derived(page.params.id);

    // The load brings the role; a save or Retry reloads it here.
    // Leaving for /roles, this page gets that page's data (no detail, no
    // error) one update before it unmounts; keep the last role then, or the
    // editor reads a null role and the app shows its error page.
    let shown: NonNullable<PageData["detail"]>["role"] | null = null;
    let role = $derived.by(() => {
        if (data.detail || data.loadError) shown = data.detail?.role ?? null;
        return shown;
    });
    $effect(() => {
        pageTitle.detail = role?.name ?? "";
    });
    let userRoleIds = $derived(data.detail?.userRoleIds ?? []);
    let loadError = $derived(data.loadError);

    async function loadData() {
        if (!user?.activeOrgId || !roleId) return;
        try {
            const res = await fetchRoleDetail(user.activeOrgId, roleId);
            role = res.role;
            userRoleIds = res.userRoleIds;
            loadError = null;
        } catch (err) {
            if (role) toast.error(errorMessage(err, "Failed to load the role."));
            else loadError = errorMessage(err, "This role couldn't be loaded.");
        }
    }

    // Save and delete throw on failure: RoleEditor shows the server's reason
    // in its error banner and, for delete, stays on the page.
    async function handleSave(updatedData: Partial<Role>) {
        if (!user?.activeOrgId || !role) return;
        const orgId = user.activeOrgId;
        unwrapVoid(
            await apiClient.PATCH("/api/v1/orgs/{orgId}/roles/{roleId}", {
                params: { path: { orgId, roleId: role.id } },
                body: {
                    name: updatedData.name ?? role.name,
                    description: updatedData.description ?? "",
                    permissions: updatedData.permissions ?? [],
                },
            }),
        );
        toast.success("Role saved");
        await loadData();
    }

    async function handleDelete(id: string) {
        if (!user?.activeOrgId) return;
        unwrapVoid(
            await apiClient.DELETE("/api/v1/orgs/{orgId}/roles/{roleId}", {
                params: { path: { orgId: user.activeOrgId, roleId: id } },
            }),
        );
    }

    function handleBack() {
        goto("/roles");
    }
</script>

{#if user && user.activeOrgId && role}
    <RoleDetailPage
        {role}
        {userRoleIds}
        userPermissions={user.permissions}
        licensed={user.instance.grants.includes("custom_roles")}
        granularPresets={buildGranularPresets(user.activeOrgId)}
        onSave={handleSave}
        onDelete={handleDelete}
        onBack={handleBack}
    />
{:else if loadError}
    <div class="p-8">
        <ErrorState title="Couldn't open this role" message={loadError} onRetry={loadData}>
            {#snippet actions()}
                <LinkButton variant="ghost" href="/roles">Back to roles</LinkButton>
            {/snippet}
        </ErrorState>
    </div>
{/if}
