<script lang="ts">
    import { goto } from "$app/navigation";
    import { apiClient } from "#lib/api/client.js";
    import { unwrap } from "#lib/api/errors.js";
    import { toast } from "@runwisp/ui/utils/toast.svelte.js";
    import { MemberInvitePage } from "@runwisp/station-ui";
    import RequireOrg from "#lib/components/RequireOrg.svelte";

    import type { PageData } from "./$types";

    let { data }: { data: PageData } = $props();
    let user = $derived(data.user);

    $effect(() => {
        if (data.rolesError) toast.error(data.rolesError);
    });

    async function handleSave(formData: {
        name: string;
        email: string;
        roles: string[];
        customPermissions: string[];
        status: "active" | "invited";
    }) {
        if (!user?.activeOrgId) return;
        const orgId = user.activeOrgId;
        const res = unwrap(
            await apiClient.POST("/api/v1/orgs/{orgId}/members/invite", {
                params: { path: { orgId } },
                body: {
                    email: formData.email,
                    name: formData.name.trim() || undefined,
                    timeZone: Intl.DateTimeFormat().resolvedOptions().timeZone,
                    roles: formData.roles,
                    permissions: formData.customPermissions,
                },
            }),
        );
        // inviteUrl is only returned when the server could not email the invite
        // (SMTP off): stay on the page so the inviter can copy the link. It may
        // be root-relative, so resolve it against this origin.
        if (res.inviteUrl) {
            return { inviteUrl: new URL(res.inviteUrl, window.location.origin).toString() };
        }
        goto("/members");
    }
</script>

<RequireOrg {user} message="Loading...">
    <MemberInvitePage
        availableRoles={data.availableRoles}
        userPermissions={user!.permissions}
        licensed={user!.instance.grants.includes("member_permissions")}
        onSave={handleSave}
    />
</RequireOrg>
