<script lang="ts">
    import { pageTitle } from "#lib/page-title.svelte.js";
    import { page } from "$app/state";
    import { goto } from "$app/navigation";
    import { apiClient } from "#lib/api/client.js";
    import { errorMessage, toastError, unwrap, unwrapVoid } from "#lib/api/errors.js";
    import { fetchMemberDetail } from "#lib/member-detail.js";
    import { canReadAudit } from "#lib/audit.js";
    import RecentChanges from "#lib/components/RecentChanges.svelte";
    import { ErrorState, LinkButton } from "@runwisp/ui";
    import { MemberDetailPage } from "@runwisp/station-ui";

    import type { PageData } from "./$types";

    let { data }: { data: PageData } = $props();
    let user = $derived(data.user);
    let memberId = $derived(page.params.id);

    // The load brings the member; a save or Retry reloads it here.
    // Leaving for /members, this page gets that page's data (no detail, no
    // error) one update before it unmounts; keep the last member then, or the
    // detail page reads a null member and the app shows its error page.
    let shown: NonNullable<PageData["detail"]>["member"] | null = null;
    let member = $derived.by(() => {
        if (data.detail || data.loadError) shown = data.detail?.member ?? null;
        return shown;
    });
    $effect(() => {
        pageTitle.detail = member?.name ?? "";
    });
    let availableRoles = $derived(data.detail?.availableRoles ?? []);
    let emailEnabled = $derived(data.detail?.emailEnabled ?? false);
    let loadError = $derived(data.loadError);
    // An invited member has no user yet, so nothing they did to show.
    let memberUserId = $derived(data.detail?.userId);

    async function loadData() {
        if (!user?.activeOrgId || !memberId) return;
        try {
            const res = await fetchMemberDetail(user.activeOrgId, memberId);
            // Your own membership isn't editable; your profile is.
            if (res.userId === user?.id) {
                goto("/profile", { replaceState: true });
                return;
            }
            member = res.member;
            emailEnabled = res.emailEnabled;
            availableRoles = res.availableRoles;
            loadError = null;
        } catch (err) {
            loadError = errorMessage(err, "This member couldn't be loaded.");
        }
    }

    async function handleSave(formData: {
        name: string;
        email: string;
        roles: string[];
        customPermissions: string[];
        status: "active" | "invited";
    }) {
        if (!user?.activeOrgId || !memberId) return;
        const orgId = user.activeOrgId;
        unwrap(
            await apiClient.PATCH("/api/v1/orgs/{orgId}/members/{memberId}", {
                params: { path: { orgId, memberId } },
                body: {
                    roles: formData.roles,
                    permissions: formData.customPermissions,
                },
            }),
        );
        await loadData();
    }

    // Re-inviting the same address is idempotent server-side: it keeps the
    // saved roles + permissions and mails a fresh token.
    async function handleResendInvite() {
        if (!user?.activeOrgId || !member) return;
        unwrap(
            await apiClient.POST("/api/v1/orgs/{orgId}/members/invite", {
                params: { path: { orgId: user.activeOrgId } },
                body: {
                    email: member.email,
                    timeZone: Intl.DateTimeFormat().resolvedOptions().timeZone,
                    roles: member.roles,
                    permissions: member.customPermissions,
                },
            }),
        );
    }

    async function handleDelete(id: string) {
        if (!user?.activeOrgId) return;
        const orgId = user.activeOrgId;
        try {
            // unwrapVoid throws on a non-2xx so we surface the failure and keep
            // the confirm modal open instead of navigating as if it succeeded.
            unwrapVoid(
                await apiClient.DELETE("/api/v1/orgs/{orgId}/members/{memberId}", {
                    params: { path: { orgId, memberId: id } },
                }),
            );
        } catch (err) {
            toastError(err, "Couldn't remove this member.");
            throw err;
        }
        goto("/members");
    }

    async function handleCopyInviteLink(): Promise<string> {
        const res = unwrap(
            await apiClient.POST("/api/v1/orgs/{orgId}/members/{memberId}/invite-link", {
                params: { path: { orgId: user!.activeOrgId!, memberId: memberId! } },
            }),
        );
        // Root-relative while the station knows no dashboard URL.
        return new URL(res.inviteUrl, window.location.origin).toString();
    }
</script>

{#if member && user}
    <MemberDetailPage
        {member}
        {availableRoles}
        userPermissions={user.permissions}
        licensed={user.instance.grants.includes("member_permissions")}
        onSave={handleSave}
        onDelete={handleDelete}
        onResendInvite={emailEnabled ? handleResendInvite : undefined}
        onCopyInviteLink={emailEnabled ? undefined : handleCopyInviteLink}
        activity={memberUserId && canReadAudit(user) ? activity : undefined}
    />
    {#snippet activity()}
        <RecentChanges orgId={user!.activeOrgId!} actor={memberUserId} title="Recent activity" />
    {/snippet}
{:else if loadError}
    <div class="p-8">
        <ErrorState title="Couldn't open this member" message={loadError} onRetry={loadData}>
            {#snippet actions()}
                <LinkButton variant="ghost" href="/members">Back to members</LinkButton>
            {/snippet}
        </ErrorState>
    </div>
{/if}
