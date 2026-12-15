export type { RoleWithOptionalUpdatedAt as Role } from "@runwisp/station-common";

// Tooltip shown on actions disabled because the viewer lacks org.manage.roles.
export const MANAGE_ROLES_REASON = "Requires the “Create, edit and delete roles” permission.";

export interface GranularPreset {
    id: string; // e.g. "task-manager"
    name: string; // e.g. "Manage a specific task"
    resourceName: string; // e.g. "Task"
    /**
     * Parsing logic
     * Returns the resource ID if the permission matches this preset's pattern
     * e.g. "tasks.123.view" -> "123"
     */
    match: (permission: string) => string | null;
    /**
     * Loader for resources
     */
    fetchResources: (query: string) => Promise<{ label: string; value: string }[]>;
    /**
     * Actions available for this preset
     */
    actions: { label: string; value: string }[];
    /**
     * Construct a permission string
     */
    format: (resourceId: string, action: string) => string;
}

/** Why your own role is read-only: editing it could lock you out. */
export const OWN_ROLE_REASON = "You can't change your own role.";

/** Why roles can't be created or edited without a license. */
export const LICENSE_ROLES_REASON =
    "Creating and editing roles needs a license. The installation's operator can add one on the Station page.";
