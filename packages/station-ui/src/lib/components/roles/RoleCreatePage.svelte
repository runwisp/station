<script lang="ts">
    import { SYSTEM_PERMISSIONS } from "@runwisp/station-common";
    import { can } from "@runwisp/station-common";
    import RoleEditor from "./RoleEditor.svelte";
    import { type Role, type GranularPreset, MANAGE_ROLES_REASON } from "./utils.js";

    let {
        onSave,
        onBack,
        granularPresets = [],
        userPermissions = [],
    } = $props<{
        onSave: (data: Partial<Role>) => Promise<void>;
        onBack: () => void;
        granularPresets?: GranularPreset[];
        userPermissions?: string[];
    }>();

    const canManage = $derived(can(userPermissions, "org.manage.roles"));
    const readOnlyReason = $derived(!canManage ? MANAGE_ROLES_REASON : undefined);
</script>

<RoleEditor
    mode="create"
    readOnly={!canManage}
    {readOnlyReason}
    {onSave}
    {onBack}
    systemPermissions={SYSTEM_PERMISSIONS}
    {granularPresets}
/>
