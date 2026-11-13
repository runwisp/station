import { permissionLabel, type MemberRole, type RoleId } from "@runwisp/station-common";

export type { RoleId } from "@runwisp/station-common";
export type MemberStatus = "active" | "invited";

// Tooltip shown on actions disabled because the viewer lacks perm.
export const requiresPermission = (perm: string) =>
    `Requires the “${permissionLabel(perm)}” permission.`;
// Tooltip shown on actions disabled because the member is the org's only owner.
export const LAST_OWNER_REASON =
    "An organization keeps at least one owner. Make someone else an owner first.";

export type Role = MemberRole;

export interface Member {
    id: string;
    name: string;
    email: string;
    roles: RoleId[];
    customPermissions: string[];
    status: MemberStatus;
    avatarUrl?: string;
    lastOwner?: boolean;
}

export function resolvePermissions(
    roles: RoleId[],
    custom: string[],
    availableRoles: Role[],
): string[] {
    const set = new Set(custom);
    for (const rid of roles) {
        const r = availableRoles.find((x) => x.id === rid);
        if (r) {
            if (r.permissions.includes("*")) return ["*"];
            r.permissions.forEach((p) => set.add(p));
        }
    }
    return Array.from(set).sort();
}
