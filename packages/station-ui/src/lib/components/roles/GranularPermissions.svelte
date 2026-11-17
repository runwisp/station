<script lang="ts">
    import { fly } from "svelte/transition";
    import { Plus, X, Server, Trash } from "@lucide/svelte";
    import { Input, Select, Checkbox, Button, Separator } from "@runwisp/ui";
    import type { Permission } from "@runwisp/station-common";
    import { SvelteMap, SvelteSet } from "svelte/reactivity";
    import type { GranularPreset } from "./utils.js";

    let {
        systemPermissions,
        selectedPermissions = $bindable([]),
        readOnly = false,
        granularPresets = [],
    } = $props<{
        systemPermissions: Permission[];
        selectedPermissions: string[];
        readOnly?: boolean;
        granularPresets?: GranularPreset[];
    }>();

    let customPermissionInput = $state("");
    let selectedPresetId = $state<string>("");
    let newResourceValue = $state<string>("");
    let newResourceOptions = $state<{ label: string; value: string }[]>([]);
    let resourceLabels = $state<Record<string, string>>({});

    const isSystem = (id: string) => systemPermissions.some((sp: Permission) => sp.id === id);

    function getOrCreatePresetMap(
        blocks: SvelteMap<string, SvelteMap<string, SvelteSet<string>>>,
        presetId: string,
    ) {
        let presetMap = blocks.get(presetId);
        if (!presetMap) {
            presetMap = new SvelteMap();
            blocks.set(presetId, presetMap);
        }
        return presetMap;
    }

    function getOrCreateResourceSet(
        presetMap: SvelteMap<string, SvelteSet<string>>,
        resourceId: string,
    ) {
        let resourceActions = presetMap.get(resourceId);
        if (!resourceActions) {
            resourceActions = new SvelteSet();
            presetMap.set(resourceId, resourceActions);
        }
        return resourceActions;
    }

    function processGranularPermission(
        p: string,
        blocks: SvelteMap<string, SvelteMap<string, SvelteSet<string>>>,
    ) {
        if (isSystem(p)) return;

        for (const preset of granularPresets) {
            const resourceId = preset.match(p);
            if (!resourceId) continue;

            const action = preset.actions.find(
                (a: { label: string; value: string }) => preset.format(resourceId, a.value) === p,
            );

            if (action) {
                const presetMap = getOrCreatePresetMap(blocks, preset.id);
                const resourceActions = getOrCreateResourceSet(presetMap, resourceId);
                resourceActions.add(action.value);
            }
            break;
        }
    }

    const granularBlocks = $derived.by(() => {
        const blocks = new SvelteMap<string, SvelteMap<string, SvelteSet<string>>>();

        granularPresets.forEach((p: GranularPreset) => blocks.set(p.id, new SvelteMap()));

        selectedPermissions.forEach((p: string) => processGranularPermission(p, blocks));

        return blocks;
    });

    const rawCustomPermissions = $derived(
        selectedPermissions.filter((p: string) => {
            if (isSystem(p)) return false;
            for (const preset of granularPresets) {
                const resourceId = preset.match(p);
                if (resourceId) {
                    return false;
                }
            }
            return true;
        }),
    );

    function updateBlockAction(
        preset: GranularPreset,
        resourceId: string,
        actionValue: string,
        checked: boolean,
    ) {
        if (readOnly) return;
        const permString = preset.format(resourceId, actionValue);

        if (checked) {
            if (!selectedPermissions.includes(permString)) {
                selectedPermissions = [...selectedPermissions, permString];
            }
        } else {
            selectedPermissions = selectedPermissions.filter((p: string) => p !== permString);
        }
    }

    function removeBlock(preset: GranularPreset, resourceId: string) {
        if (readOnly) return;
        const toRemove = preset.actions.map((a: { label: string; value: string }) =>
            preset.format(resourceId, a.value),
        );
        selectedPermissions = selectedPermissions.filter((p: string) => !toRemove.includes(p));
    }

    function addCustomPermission() {
        if (readOnly || !customPermissionInput) return;
        const val = customPermissionInput.trim();
        if (val && !selectedPermissions.includes(val)) {
            selectedPermissions = [...selectedPermissions, val];
            customPermissionInput = "";
        }
    }

    function removeCustomPermission(perm: string) {
        if (readOnly) return;
        selectedPermissions = selectedPermissions.filter((p: string) => p !== perm);
    }

    async function handlePresetSearch(query: string) {
        if (!selectedPresetId) return;
        const preset = granularPresets.find((p: GranularPreset) => p.id === selectedPresetId);
        if (preset) {
            newResourceOptions = await preset.fetchResources(query);
        }
    }

    function handleAddBlock() {
        if (!selectedPresetId || !newResourceValue) return;
        const preset = granularPresets.find((p: GranularPreset) => p.id === selectedPresetId);
        if (!preset) return;

        const option = newResourceOptions.find((o) => o.value === newResourceValue);
        if (option) {
            resourceLabels[newResourceValue] = option.label;
        }

        const defaultAction = preset.actions[0];
        if (defaultAction) {
            updateBlockAction(preset, newResourceValue, defaultAction.value, true);
        }

        newResourceValue = "";
    }

    $effect(() => {
        if (!selectedPresetId && granularPresets.length > 0) {
            selectedPresetId = granularPresets[0].id;
        }
    });
</script>

<!-- Custom / Granular Tab -->
<div in:fly={{ y: 10, duration: 300, delay: 100 }} class="space-y-8">
    {#if !readOnly}
        <!-- 1. Add New Granular Permission -->
        <div class="border-outline bg-surface-raised rounded-md border p-6 shadow-sm">
            <h3 class="text-on-surface mb-4 flex items-center gap-2 text-sm font-semibold">
                <Plus size={16} />
                Add granular permission
            </h3>

            <div class="flex items-end gap-3">
                {#if granularPresets.length > 1}
                    <div class="w-1/3">
                        <Select
                            label="Type"
                            options={granularPresets.map((p: GranularPreset) => ({
                                label: p.name,
                                value: p.id,
                            }))}
                            bind:value={selectedPresetId}
                        />
                    </div>
                {/if}

                {#if selectedPresetId}
                    {@const preset = granularPresets.find(
                        (p: GranularPreset) => p.id === selectedPresetId,
                    )}
                    <div class="flex-1">
                        <Select
                            label={preset?.resourceName + " Name"}
                            placeholder={`Select a ${preset?.resourceName?.toLowerCase()}…`}
                            bind:value={newResourceValue}
                            searchable
                            onsearch={handlePresetSearch}
                            options={newResourceOptions}
                        />
                    </div>
                    <Button
                        variant="primary"
                        onclick={handleAddBlock}
                        disabled={!newResourceValue}
                        class="mb-0.5"
                    >
                        Add
                    </Button>
                {/if}
            </div>
        </div>
    {/if}

    <!-- 2. Active Granular Blocks -->
    {#if granularPresets.length > 0}
        <div class="space-y-3">
            {#each granularPresets as preset (preset.id)}
                {@const blocks = granularBlocks.get(preset.id)}
                {#if blocks && blocks.size > 0}
                    <div
                        class="text-on-surface-muted mt-4 flex items-center gap-2 text-xs font-semibold tracking-wider uppercase"
                    >
                        {preset.name} Permissions
                    </div>

                    {#each blocks.entries() as [resourceId, actions] (resourceId)}
                        <div
                            class="group border-outline bg-surface-raised hover:border-outline-hover relative flex items-center justify-between rounded-md border p-4 shadow-sm transition-all hover:shadow-md"
                        >
                            <div class="flex flex-1 flex-col gap-1.5">
                                <div class="flex items-center gap-2">
                                    <div
                                        class="bg-surface-sunken text-on-surface-muted flex h-6 w-6 items-center justify-center rounded-md"
                                    >
                                        <Server size={14} />
                                    </div>
                                    <div>
                                        <span class="text-on-surface leading-none font-medium">
                                            {resourceLabels[resourceId] || resourceId}
                                        </span>
                                        {#if resourceLabels[resourceId]}
                                            <span
                                                class="text-on-surface-faint ml-1.5 font-mono text-[10px]"
                                            >
                                                {resourceId}
                                            </span>
                                        {/if}
                                    </div>
                                </div>

                                <div class="flex items-center gap-4 pl-8">
                                    {#each preset.actions as action (action.value)}
                                        <Checkbox
                                            checked={actions.has(action.value)}
                                            onchange={(e) =>
                                                updateBlockAction(
                                                    preset,
                                                    resourceId,
                                                    action.value,
                                                    e.currentTarget.checked,
                                                )}
                                            label={action.label}
                                            size="sm"
                                        />
                                    {/each}
                                </div>
                            </div>

                            {#if !readOnly}
                                <button
                                    onclick={() => removeBlock(preset, resourceId)}
                                    class="hover:bg-danger-soft hover:text-danger-soft-text mr-2 rounded-md p-2 transition-all focus-visible:opacity-100 pointer-fine:opacity-0 pointer-fine:group-hover:opacity-100"
                                    title="Remove all permissions for this resource"
                                    aria-label="Remove all permissions for this resource"
                                >
                                    <Trash size={16} />
                                </button>
                            {/if}
                        </div>
                    {/each}
                {/if}
            {/each}
        </div>
    {/if}

    <!-- 3. Raw Custom Permissions -->
    <!-- -mb-4 collapses with the parent's space-y-8 to leave 16px under the rule. -->
    <Separator class="-mb-4" />
    <div class="space-y-4">
        <h4 class="text-on-surface-muted text-xs font-semibold tracking-wider uppercase">
            Advanced / raw permissions
        </h4>

        {#if !readOnly}
            <div class="flex gap-2">
                <div class="group relative flex-1">
                    <Input
                        aria-label="Raw permission"
                        placeholder="e.g. some.custom.permission"
                        bind:value={customPermissionInput}
                        onkeydown={(e) => e.key === "Enter" && addCustomPermission()}
                        class="!bg-surface-raised font-mono text-sm shadow-sm"
                    />
                </div>
                <Button
                    variant="secondary"
                    onclick={addCustomPermission}
                    disabled={!customPermissionInput}
                >
                    Add
                </Button>
            </div>
        {/if}

        {#if rawCustomPermissions.length === 0}
            <p class="text-on-surface-faint text-sm italic">No raw custom permissions.</p>
        {:else}
            <div class="flex flex-wrap gap-3">
                {#each rawCustomPermissions as perm (perm)}
                    <div
                        class="group border-outline bg-surface-raised hover:border-outline-hover relative flex items-center overflow-hidden rounded-md border shadow-sm transition-all hover:shadow-md"
                    >
                        <div class="text-on-surface px-3 py-2 font-mono text-sm font-medium">
                            {perm}
                        </div>

                        {#if !readOnly}
                            <button
                                type="button"
                                aria-label={`Remove ${perm}`}
                                onclick={() => removeCustomPermission(perm)}
                                class="hover:bg-danger-soft hover:text-danger-soft-text border-outline-faint bg-surface-raised text-on-surface-faint flex h-full items-center justify-center border-l px-2 transition-colors"
                            >
                                <X size={14} />
                            </button>
                        {/if}
                    </div>
                {/each}
            </div>
        {/if}
    </div>
</div>
