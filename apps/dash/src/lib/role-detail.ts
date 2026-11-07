import { apiClient } from "#lib/api/client.js";
import { unwrap } from "#lib/api/errors.js";
import { toRole } from "#lib/api/mappers.js";
import type { Role } from "@runwisp/station-ui";

export interface RoleDetail {
    role: Role;
    /** The viewer's own role IDs. */
    userRoleIds: string[];
}

// fetchRoleDetail reads a role and the viewer's own roles.
export async function fetchRoleDetail(orgId: string, roleId: string): Promise<RoleDetail> {
    const [roleRes, meRes] = await Promise.all([
        apiClient
            .GET("/api/v1/orgs/{orgId}/roles/{roleId}", { params: { path: { orgId, roleId } } })
            .then(unwrap),
        apiClient
            .GET("/api/v1/orgs/{orgId}/members/me", { params: { path: { orgId } } })
            .then(unwrap),
    ]);
    return { role: toRole(roleRes.role, orgId), userRoleIds: meRes.member.roles ?? [] };
}
