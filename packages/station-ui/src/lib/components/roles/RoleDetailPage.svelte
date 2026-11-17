<script lang="ts">
    import { SYSTEM_PERMISSIONS } from "@runwisp/station-common";
    import { can } from "@runwisp/station-common";
    import RoleEditor from "./RoleEditor.svelte";
    import {
        type Role,
        type GranularPreset,
        LICENSE_ROLES_REASON,
        MANAGE_ROLES_REASON,
    } from "./utils.js";

    let {
        role,
        userRoleIds = [],
        userPermissions = [],
        hasEditPermission,
        onSave,
        onDelete,
        onBack,
        granularPresets = [],
        licensed = true,
    } = $props<{
        role: Role;
        userRoleIds?: string[];
        userPermissions?: string[];
        hasEditPermission?: boolean;
        onSave: (data: Partial<Role>) => Promise<void>;
        onDelete: (id: string) => Promise<void>;
        onBack: () => void;
        granularPresets?: GranularPreset[];
        /** A license is in force; without one roles are read-only. */
        licensed?: boolean;
    }>();

    const effectiveEditPermission = $derived(
        hasEditPermission ?? can(userPermissions, "org.manage.roles"),
    );
    const isMyRole = $derived(userRoleIds.includes(role.id));
    const isReadOnly = $derived(!effectiveEditPermission || isMyRole || !licensed);

    const readOnlyReason = $derived.by(() => {
        if (!effectiveEditPermission) return MANAGE_ROLES_REASON;
        if (isMyRole) return "You cannot edit your own role to prevent accidental lockout.";
        if (!licensed) return LICENSE_ROLES_REASON;
        return undefined;
    });
</script>

<RoleEditor
    mode="edit"
    initialRole={role}
    readOnly={isReadOnly}
    {readOnlyReason}
    {onSave}
    {onDelete}
    {onBack}
    systemPermissions={SYSTEM_PERMISSIONS}
    {granularPresets}
/>
