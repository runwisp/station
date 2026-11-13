import type { Member, MemberStatus, RoleId } from "./utils.js";

// A `type` (not `interface`) so it gets the implicit index signature that
// DetailPageState's `TForm extends Record<string, unknown>` constraint needs,
// matching TaskEditFields / RunnerEditFields.
export type MemberEditFields = {
    name: string;
    email: string;
    roles: RoleId[];
    customPermissions: string[];
    status: MemberStatus;
};

export function pickMemberEditFields(member: Member): MemberEditFields {
    return {
        name: member.name,
        email: member.email,
        roles: [...(member.roles ?? [])],
        customPermissions: [...(member.customPermissions ?? [])],
        status: member.status,
    };
}

export function createMemberEditSnapshot(form: MemberEditFields): string {
    return JSON.stringify({
        ...form,
        roles: [...(form.roles ?? [])].sort(),
        customPermissions: [...(form.customPermissions ?? [])].sort(),
    });
}
