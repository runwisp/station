<script lang="ts">
    import { Button, Input, Separator } from "@runwisp/ui";
    import { Key } from "@lucide/svelte";
    import RoleCard from "./RoleCard.svelte";
    import PermissionTag from "./PermissionTag.svelte";
    import { resolvePermissions } from "./utils.js";
    import { SYSTEM_PERMISSIONS } from "@runwisp/station-common";
    import type { RoleId, Role } from "./utils.js";

    let {
        roles = $bindable([]),
        customPermissions = $bindable([]),
        availableRoles = [],
        licensed = true,
    } = $props<{
        roles: RoleId[];
        customPermissions: string[];
        availableRoles: Role[];
        /** A license is in force; without one no permission can be added, only removed. */
        licensed?: boolean;
    }>();

    let newPermInput = $state("");

    const effectivePermissions = $derived(
        resolvePermissions(roles, customPermissions, availableRoles),
    );

    function toggleRole(roleId: RoleId) {
        roles = roles.includes(roleId)
            ? roles.filter((r: RoleId) => r !== roleId)
            : [...roles, roleId];
    }

    function addPermission() {
        const perm = newPermInput.trim();
        if (!perm) return;
        if (!customPermissions.includes(perm)) {
            customPermissions = [...customPermissions, perm];
        }
        newPermInput = "";
    }

    function removePermission(p: string) {
        customPermissions = customPermissions.filter((x: string) => x !== p);
    }
</script>

<div class="space-y-8">
    <section>
        <h4 class="text-on-surface mb-4 text-base font-semibold">Assigned roles</h4>
        <div class="grid grid-cols-1 gap-3 sm:grid-cols-2">
            {#each availableRoles as role (role.id)}
                <RoleCard {role} currentRoles={roles} onToggle={toggleRole} />
            {/each}
        </div>
    </section>

    <Separator />

    <section>
        <h4 class="text-on-surface flex items-center gap-2 text-base font-semibold">
            Effective permissions
            <span
                class="bg-surface-sunken text-on-surface-muted rounded-full px-2 py-0.5 text-xs font-normal"
            >
                {effectivePermissions.length} active
            </span>
        </h4>
        <p class="text-on-surface-muted mb-4 text-sm">
            Combined access from all roles and direct assignments.
        </p>

        {#if !licensed}
            <p class="text-on-surface-muted mb-4 text-sm">
                Giving a member permissions of their own needs a license. The installation's
                operator can add one on the Station page.
            </p>
        {:else}
            <div class="mb-4 flex max-w-lg gap-2">
                <div class="relative flex-1">
                    <Key class="text-on-surface-faint absolute top-2.5 left-3" size={16} />
                    <!-- Free text stays allowed for scoped permissions; the datalist
                     suggests the system ones with readable names. -->
                    <Input
                        aria-label="Add a permission"
                        placeholder="Add a permission, e.g. tasks.run.start"
                        list="member-permission-suggestions"
                        bind:value={newPermInput}
                        class="pl-9"
                        onkeydown={(e) => e.key === "Enter" && addPermission()}
                    />
                </div>
                <Button variant="secondary" onclick={addPermission} disabled={!newPermInput.trim()}>
                    Add
                </Button>
                <datalist id="member-permission-suggestions">
                    {#each SYSTEM_PERMISSIONS as p (p.id)}
                        <option value={p.id}>{p.label}</option>
                    {/each}
                </datalist>
            </div>
        {/if}

        <div
            class="border-outline bg-surface/50 flex min-h-25 flex-wrap content-start gap-2 rounded-[3px] border p-4"
        >
            {#if effectivePermissions.length === 0}
                <div class="text-on-surface-faint w-full py-4 text-center text-sm italic">
                    No permissions granted
                </div>
            {/if}

            {#each effectivePermissions as perm (perm)}
                <PermissionTag permission={perm} {customPermissions} onRemove={removePermission} />
            {/each}
        </div>
    </section>
</div>
