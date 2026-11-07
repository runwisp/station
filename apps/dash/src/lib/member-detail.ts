import { apiClient } from "#lib/api/client.js";
import { unwrap } from "#lib/api/errors.js";
import { toMemberRole } from "#lib/api/mappers.js";
import type { Member, MemberRole } from "@runwisp/station-ui";

export interface MemberDetail {
    member: Member;
    /** The member's user; your own membership isn't editable, your profile is. */
    userId?: string;
    emailEnabled: boolean;
    availableRoles: MemberRole[];
}

// fetchMemberDetail reads a member and the org's roles to pick from.
export async function fetchMemberDetail(orgId: string, memberId: string): Promise<MemberDetail> {
    const [memberRes, rolesRes] = await Promise.all([
        apiClient
            .GET("/api/v1/orgs/{orgId}/members/{memberId}", {
                params: { path: { orgId, memberId } },
            })
            .then(unwrap),
        apiClient
            .GET("/api/v1/orgs/{orgId}/roles", {
                // An org has at most 100 roles, so one page of 200 holds them all.
                params: { path: { orgId }, query: { limit: 200 } },
            })
            .then(unwrap),
    ]);
    const m = memberRes.member;
    return {
        member: {
            id: m.id,
            name: m.user?.name ?? m.invitedName ?? m.invitedEmail ?? "Unknown",
            email: m.user?.email ?? m.invitedEmail ?? "Unknown",
            roles: m.roles ?? [],
            customPermissions: m.permissions ?? [],
            status: m.status as Member["status"],
            avatarUrl: m.user?.image ?? undefined,
            lastOwner: m.lastOwner,
        },
        userId: m.userId,
        emailEnabled: memberRes.emailEnabled,
        availableRoles: (rolesRes.roles ?? []).map(toMemberRole),
    };
}
